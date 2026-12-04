package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

type composeTestRoundTripper func(*http.Request) (*http.Response, error)

func (f composeTestRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestManagedComposeAuthLimitsTheCredentialToTheFixedUpstream(t *testing.T) {
	records := 0
	upstream := &url.URL{Scheme: "https", Host: "api.openai.com"}
	proxy := composeAuthHandler(upstream, "fixture-private-key", composeTestRoundTripper(func(request *http.Request) (*http.Response, error) {
		records++
		if request.URL.Scheme != "https" || request.URL.Host != "api.openai.com" || request.Host != "api.openai.com" ||
			request.URL.Path != "/v1/responses" || request.Header.Get("Authorization") != "Bearer fixture-private-key" ||
			request.Header.Get("OpenAI-Project") != "" {
			t.Fatalf("unexpected upstream request: %+v", request)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Authorization": []string{"fixture-private-key"}},
			Body: io.NopCloser(strings.NewReader("API fixture body")),
		}, nil
	}), func(remote string) bool { return remote == "127.0.0.1:5555" })
	for _, tc := range []struct {
		path, marker, address string
		expected              int
	}{
		{"/v1/responses", composeProxyClient, "127.0.0.1:5555", 200},
		{"/v1/responses", composeProxyClient, "127.0.0.1:5556", 403},
		{"/v1/responses", "other", "127.0.0.1:5555", 403},
		{"/v1/files", composeProxyClient, "127.0.0.1:5555", 403},
		{"/v1/../v1/responses", composeProxyClient, "127.0.0.1:5555", 403},
	} {
		request := httptest.NewRequest(http.MethodPost, "http://127.0.0.1"+tc.path, strings.NewReader("{}"))
		request.Header.Set("Authorization", "Bearer "+tc.marker)
		request.RemoteAddr = tc.address
		request.Header.Set("OpenAI-Project", "unapproved-fixture-project")
		response := httptest.NewRecorder()
		proxy.ServeHTTP(response, request)
		if response.Code != tc.expected || response.Header().Get("Authorization") != "" || strings.Contains(response.Body.String(), "fixture-private-key") {
			t.Fatalf("unexpected proxy result %d %s", response.Code, response.Body.String())
		}
	}
	if records != 1 {
		t.Fatalf("observed %d upstream requests", records)
	}
}

func TestManagedComposeSocketChecksExactProcessTuple(t *testing.T) {
	table := `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt uid timeout inode
  0: 0100007F:0FA0 0100007F:222D 01 00000000:00000000 00:00000000 00000000 65534 0 9182
  1: 0100007F:0FA1 0100007F:222D 06 00000000:00000000 00:00000000 00000000 65534 0 9183
`
	if inode := composeSocketInode(strings.NewReader(table), 4000, 8749); inode != "9182" {
		t.Fatalf("exact socket inode = %q", inode)
	}
	for _, pair := range [][2]uint16{{4001, 8749}, {4000, 8750}} {
		if inode := composeSocketInode(strings.NewReader(table), pair[0], pair[1]); inode != "" {
			t.Fatalf("unowned or inexact socket matched: %q", inode)
		}
	}
}
