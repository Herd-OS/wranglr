package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"time"
)

const (
	composeProxyAddress = "127.0.0.1:8749"
	composeProxyBase    = "http://" + composeProxyAddress + "/v1"
	composeProxyClient  = "wranglr-boundary-local"
)

// The credential lives only in the root supervisor. Native tools and
// repository commands run as another UID and receive only a local marker.
func runComposeAuth(ctx context.Context, path string) (func(), error) {
	raw, err := os.ReadFile(path)
	key := strings.TrimSpace(string(raw))
	if err != nil || len(raw) > 4096 || key == "" || strings.ContainsAny(key, "\r\n\x00") {
		return nil, errors.New("isolated native authentication is unavailable")
	}
	listener, err := net.Listen("tcp4", composeProxyAddress)
	if err != nil {
		return nil, errors.New("managed native authentication channel could not be opened")
	}
	upstream := &url.URL{Scheme: "https", Host: "api.openai.com"}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.ResponseHeaderTimeout = 60 * time.Second
	server := &http.Server{
		Handler: composeAuthHandler(upstream, key, transport), ReadHeaderTimeout: 5 * time.Second,
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	go func() { _ = server.Serve(listener) }()
	close := func() { _ = server.Close(); transport.CloseIdleConnections() }
	return close, nil
}

func composeAuthHandler(upstream *url.URL, key string, transport http.RoundTripper) http.Handler {
	proxy := &httputil.ReverseProxy{Transport: transport,
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(upstream)
			r.Out.Host = upstream.Host
			r.Out.Header.Set("Authorization", "Bearer "+key)
			r.Out.Header.Del("OpenAI-Organization")
			r.Out.Header.Del("OpenAI-Project")
		},
		ModifyResponse: func(resp *http.Response) error {
			if resp.StatusCode >= 300 && resp.StatusCode < 400 {
				return errors.New("unexpected native API redirect")
			}
			resp.Header.Del("Authorization")
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(w, "managed native API unavailable", http.StatusBadGateway)
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		valid := r.URL.Path == "/v1/responses" && (r.Method == http.MethodPost ||
			r.Method == http.MethodGet && strings.EqualFold(r.Header.Get("Upgrade"), "websocket")) ||
			r.URL.Path == "/v1/models" && r.Method == http.MethodGet
		if !valid || r.URL.EscapedPath() != r.URL.Path || r.Header.Get("Authorization") != "Bearer "+composeProxyClient {
			http.Error(w, "managed API path or client refused", http.StatusForbidden)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 32<<20)
		proxy.ServeHTTP(w, r)
	})
}
