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
	}))
	for _, tc := range []struct {
		path, marker string
		expected     int
	}{
		{"/v1/responses", composeProxyClient, 200}, {"/v1/responses", "other", 403},
		{"/v1/files", composeProxyClient, 403}, {"/v1/../v1/responses", composeProxyClient, 403},
	} {
		request := httptest.NewRequest(http.MethodPost, "http://127.0.0.1"+tc.path, strings.NewReader("{}"))
		request.Header.Set("Authorization", "Bearer "+tc.marker)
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
