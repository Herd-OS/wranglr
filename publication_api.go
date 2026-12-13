package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

func continuationAPI(ctx context.Context, host, path string, result any) error {
	return githubPublicationAPI(ctx, host, http.MethodGet, path, nil, result)
}

func postContinuationAPI(ctx context.Context, host, path string, body, result any) error {
	return githubPublicationAPI(ctx, host, http.MethodPost, path, body, result)
}

func githubPublicationAPI(ctx context.Context, host, method, path string, body, result any) error {
	if !draftRepository.MatchString(host + "/endpoint/verification") {
		return errors.New("invalid sealed GitHub host")
	}
	relative, err := url.Parse(path)
	if err != nil || relative.IsAbs() || relative.Host != "" || relative.Fragment != "" ||
		!strings.HasPrefix(relative.Path, "repos/") {
		return errors.New("invalid repository-scoped GitHub API path")
	}
	api := "https://" + host + "/api/v3/"
	if host == "github.com" {
		api = "https://api.github.com/"
	}
	req, err := publicationAPIRequest(ctx, method, api+relative.String(), body)
	if err != nil {
		return err
	}
	token, err := publicationHostToken(ctx, host)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	defer transport.CloseIdleConnections()
	return doPublicationRequest(transport, req, result)
}

func publicationHostToken(ctx context.Context, host string) (string, error) {
	cmd := boundedCommand(ctx, "", "gh", "auth", "token", "--hostname", host)
	cmd.Env = continuationHostEnv()
	data, err := continuationCommand(cmd)
	token := strings.TrimSpace(string(data))
	if err != nil || token == "" || strings.ContainsAny(token, " \t\r\n") {
		return "", errors.New("could not read the credential for the sealed GitHub host")
	}
	return token, nil
}

func publicationGitHTTPSHost(dest draftIntent) (string, error) {
	match := draftRepository.FindStringSubmatch(dest.Repository)
	if len(match) == 0 || dest.Transport != "https" || strings.TrimSuffix(dest.PushEndpoint, ".git") != "https://"+dest.Repository {
		return "", errors.New("HTTPS Git credential requires the exact sealed repository endpoint")
	}
	return match[1], nil
}

func publicationGitHTTPSEnv(endpoint, token string) []string {
	// Git URL matching makes this credential available only below the
	// sealed repo URL. Keep it out of argv and strip inherited Git tracing.
	return []string{
		"GIT_CONFIG_COUNT=2",
		"GIT_CONFIG_KEY_0=http.extraHeader",
		"GIT_CONFIG_VALUE_0=",
		"GIT_CONFIG_KEY_1=http." + endpoint + ".extraHeader",
		"GIT_CONFIG_VALUE_1=Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token)),
	}
}

func publicationAPIRequest(ctx context.Context, method, endpoint string, body any) (*http.Request, error) {
	var input io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		input = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, input)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, nil
}

func doPublicationRequest(transport http.RoundTripper, req *http.Request, result any) error {
	client := http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return errors.New("request to the sealed GitHub API failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("sealed GitHub API returned HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, smallFileLimit+1))
	if err != nil || len(data) > smallFileLimit {
		return errors.New("could not read bounded GitHub API response")
	}
	if err := json.Unmarshal(data, result); err != nil {
		return errors.New("could not decode GitHub API response")
	}
	return nil
}
