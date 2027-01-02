package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// isRequired is evaluated on each structured context for the numbered PR.
// Refuse a truncated rollup, including a missing requiredness answer.
const ciQuery = `query($owner:String!, $repo:String!, $number:Int!, $pr:ID!) {
 repository(owner:$owner,name:$repo) {
 pullRequest(number:$number) { id headRefOid commits(last:1) { nodes { commit {
 oid statusCheckRollup { contexts(first:100) { totalCount pageInfo { hasNextPage }
 nodes { __typename
 ... on CheckRun { name id detailsUrl status conclusion isRequired(pullRequestId:$pr) }
 ... on StatusContext { context isRequired(pullRequestId:$pr) }
 } } }
 } } } }
 }
}`

func readCIRollup(ctx context.Context, d ciDelivery) ([]byte, error) {
	parts := strings.Split(d.Destination.Repository, "/")
	cmd := boundedCommand(ctx, "", "gh", "api", "--hostname", parts[0], "graphql", "-f", "query="+ciQuery,
		"-f", "owner="+parts[1], "-f", "repo="+parts[2], "-F", "number="+strconv.FormatInt(d.PR.Number, 10), "-f", "pr="+d.PR.NodeID)
	cmd.Env = continuationHostEnv()
	return continuationCommand(cmd)
}

func readCILog(ctx context.Context, d ciDelivery, id int64) ([]byte, error) {
	host, repo, _ := strings.Cut(d.Destination.Repository, "/")
	api := "https://" + host + "/api/v3/"
	if host == "github.com" {
		api = "https://api.github.com/"
	}
	token, err := publicationHostToken(ctx, host)
	if err != nil {
		return nil, err
	}
	req, err := publicationAPIRequest(ctx, http.MethodGet, fmt.Sprintf("%srepos/%s/actions/jobs/%d/logs", api, repo, id), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	defer t.CloseIdleConnections()
	return ciLogHops(t, req, d.Policy.LogHosts)
}
func ciLogHops(t http.RoundTripper, req *http.Request, hosts []string) ([]byte, error) {
	invalid := errors.New("job log unavailable")
	// RoundTrip never follows a Location or synthesizes Referer or cookies.
	resp, err := t.RoundTrip(req)
	if err != nil {
		return nil, invalid
	}
	if resp.StatusCode == 302 {
		resp.Body.Close()
		u, err := url.Parse(resp.Header.Get("Location"))
		if err != nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" || u.Host == "" || u.Host != u.Hostname() || !slices.Contains(hosts, u.Host) || !signedLogQuery(u) || u.Path == "" {
			return nil, invalid
		}
		next, err := http.NewRequestWithContext(req.Context(), http.MethodGet, u.String(), nil)
		if err != nil {
			return nil, invalid
		}
		resp, err = t.RoundTrip(next)
		if err != nil {
			return nil, invalid
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, invalid
	}
	const limit = 8 << 20
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(b) > limit {
		return nil, invalid
	}
	return b, nil
}

// GitHub log storage uses SAS, S3/CloudFront or Google signed downloads.
func signedLogQuery(u *url.URL) bool {
	for _, key := range []string{"sig", "Signature", "X-Amz-Signature", "X-Goog-Signature"} {
		if u.Query().Get(key) != "" {
			return true
		}
	}
	return false
}
