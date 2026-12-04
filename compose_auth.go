package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	composeProxyAddress = "127.0.0.1:8749"
	composeProxyBase    = "http://" + composeProxyAddress + "/v1"
	composeProxyClient  = "wranglr-boundary-local"
)

// The credential lives only in the root supervisor. Native tools and
// repository commands run as another UID and receive only a local marker.
func runComposeAuth(ctx context.Context, path string, authorize func(string) bool) (func(), error) {
	key, err := readComposeAuth(path)
	if err != nil {
		return nil, err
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
		Handler: composeAuthHandler(upstream, key, transport, authorize), ReadHeaderTimeout: 5 * time.Second,
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	go func() { _ = server.Serve(listener) }()
	close := func() { _ = server.Close(); transport.CloseIdleConnections() }
	return close, nil
}

func composeAuthHandler(upstream *url.URL, key string, transport http.RoundTripper, authorize func(string) bool) http.Handler {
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
			resp.Header.Del("Set-Cookie")
			if resp.StatusCode >= 400 {
				_ = resp.Body.Close()
				body := `{"error":{"message":"managed upstream rejected the native request","type":"managed_upstream_error"}}`
				resp.Body = io.NopCloser(strings.NewReader(body))
				resp.ContentLength = int64(len(body))
				resp.Header.Set("Content-Type", "application/json")
				resp.Header.Del("Content-Encoding")
				resp.Header.Del("Content-Length")
			}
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
		if !valid || r.URL.EscapedPath() != r.URL.Path || r.Header.Get("Authorization") != "Bearer "+composeProxyClient || !authorize(r.RemoteAddr) {
			http.Error(w, "managed API path or client refused", http.StatusForbidden)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 32<<20)
		proxy.ServeHTTP(w, r)
	})
}

func readComposeAuth(path string) (string, error) {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return "", errors.New("isolated native authentication file is unavailable")
	}
	defer root.Close()
	f, size, err := openImplementationFile(root, filepath.Base(path))
	if err != nil {
		return "", errors.New("isolated native authentication file could not be opened safely")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Mode().Perm() != 0600 || size < 1 || size > 4096 {
		return "", errors.New("isolated native authentication file has an unsupported type, size, or mode")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid == composeNativeUID || stat.Uid == composeCheckUID {
		return "", errors.New("isolated native authentication file is readable by a job UID")
	}
	data, err := io.ReadAll(io.LimitReader(f, 4097))
	key := strings.TrimSpace(string(data))
	if err != nil || int64(len(data)) != size || key == "" || strings.ContainsAny(key, "\r\n\x00") {
		return "", errors.New("isolated native authentication key is missing or invalid")
	}
	return key, nil
}
