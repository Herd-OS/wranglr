package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

func fetchPluginAsset(tag, name string, limit int64) ([]byte, error) {
	client := http.Client{Timeout: 45 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 4 || req.URL.Scheme != "https" || req.URL.Hostname() != "release-assets.githubusercontent.com" {
			return errors.New("unexpected release redirect")
		}
		return nil
	}}
	resp, err := client.Get("https://github.com/Herd-OS/wranglr/releases/download/" + tag + "/" + name)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", name, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s exceeds download limit", name)
	}
	return data, err
}
