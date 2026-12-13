package main

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

type publicationTestTransport func(*http.Request) (*http.Response, error)

func (f publicationTestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestManagedComposeReviewedContinuationRejectsAuthenticatedRedirects(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodPatch} {
		for _, redirect := range []string{"https://api.github.com/repos/other/repo", "https://example.invalid/other"} {
			t.Run(method+" "+redirect, func(t *testing.T) {
				var body any
				if method == http.MethodPatch {
					body = managedDraftStopPatch{Body: "fixture summary"}
				}
				req := fixtureValue(publicationAPIRequest(t.Context(), method, "https://api.github.com/repos/team/repo/pulls", body))
				req.Header.Set("Authorization", "Bearer fixture")
				count := 0
				transport := publicationTestTransport(func(got *http.Request) (*http.Response, error) {
					count++
					if got.URL.String() != req.URL.String() || got.Method != method ||
						got.Header.Get("Authorization") != "Bearer fixture" {
						t.Fatalf("unexpected authenticated request %s %s", got.Method, got.URL)
					}
					return &http.Response{
						StatusCode: http.StatusTemporaryRedirect,
						Header:     http.Header{"Location": {redirect}},
						Body:       io.NopCloser(strings.NewReader("{}")),
					}, nil
				})
				err := doPublicationRequest(transport, req, new(publicationPull))
				if count != 1 || err == nil || !strings.Contains(err.Error(), "HTTP 307") {
					t.Fatalf("redirect was not refused: requests=%d, error=%v", count, err)
				}
			})
		}
	}
}

func TestManagedComposeReviewedContinuationPinsGitHTTPSCredential(t *testing.T) {
	destination := draftIntent{
		Repository: "github.example.invalid/team/project", Transport: "https",
		PushEndpoint: "https://github.example.invalid/team/project.git",
	}
	if host, err := publicationGitHTTPSHost(destination); host != "github.example.invalid" || err != nil {
		t.Fatalf("did not select the sealed host: %q, %v", host, err)
	}
	bad := destination
	bad.PushEndpoint = "https://github.example.invalid/team/other.git"
	if _, err := publicationGitHTTPSHost(bad); err == nil {
		t.Fatal("accepted a credential route outside the sealed repository")
	}
	env := publicationGitHTTPSEnv(destination.PushEndpoint, "fixture-token")
	g := planningGit{dir: t.TempDir()}
	for _, tc := range []struct {
		url  string
		want string
	}{
		{destination.PushEndpoint + "/info/refs", "Authorization: Basic eC1hY2Nlc3MtdG9rZW46Zml4dHVyZS10b2tlbg=="},
		{"https://github.example.invalid/team/project.git-other/info/refs", ""},
		{"https://other.example.invalid/team/project.git/info/refs", ""},
	} {
		cmd := g.command(env, "config", "--get-urlmatch", "http.extraHeader", tc.url)
		for _, arg := range cmd.Args {
			if strings.Contains(arg, "fixture-token") || tc.want != "" && strings.Contains(arg, tc.want) {
				t.Fatal("credential leaked into Git arguments")
			}
		}
		got, err := cmd.Output()
		if err != nil || strings.TrimSpace(string(got)) != tc.want {
			t.Fatalf("incorrect credential route for %s: %v", tc.url, err)
		}
	}
}
