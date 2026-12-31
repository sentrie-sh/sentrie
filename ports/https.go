// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package ports

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/sentrie-sh/sentrie/box"
	"github.com/sentrie-sh/sentrie/loader"
	"github.com/sentrie-sh/sentrie/runtime"
)

// httpSource loads a JSON document with GET.
type httpSource struct {
	url     string
	token   string // "" sends no Authorization
	timeout time.Duration
	names   []string
	client  http.RoundTripper

	last dataset // the last body that arrived
	kept dataset // the same if every declaration took it, else empty
}

// dataset identifies a body that was loaded.
type dataset struct {
	etag    string // "" when the source sent none
	digest  string
	version string // the ETag if it identifies the body, else the digest
}

func newHTTPSource(url, token string, timeout time.Duration, names []string) *httpSource {
	return &httpSource{url: url, token: token, timeout: timeout, names: names, client: newTransport()}
}

// newTransport returns what the sources send requests with. Unlike http.Client, a
// transport follows no redirect, which could send the credentials, or the trust in
// the source, to another host. Its errors do not hold the address either, whose
// query may be a key.
func newTransport() http.RoundTripper {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxResponseHeaderBytes = 64 << 10
	return transport
}

// checkStatus fails for every status but 200.
func checkStatus(code int) error {
	switch {
	case code == http.StatusOK:
		return nil
	case code >= 300 && code < 400 && code != http.StatusNotModified:
		return fmt.Errorf("the source answered %d, and redirects are not followed", code)
	}
	return fmt.Errorf("the source answered %d", code)
}

func (s *httpSource) taken(all bool) {
	s.kept = dataset{}
	if all {
		s.kept = s.last
	}
}

func (s *httpSource) load(parent context.Context) (runtime.DataDelivery, error) {
	ctx, cancel := context.WithTimeout(parent, s.timeout)
	defer cancel()
	// max_age counts from before the request: the source cannot have confirmed
	// anything newer than its answer.
	d := runtime.DataDelivery{At: time.Now()}
	body, etag, err := s.get(ctx)
	if err != nil {
		if ctx.Err() != nil && parent.Err() == nil {
			return d, fmt.Errorf("the source did not answer in full within the timeout of %s", s.timeout)
		}
		return d, err
	}
	if body != nil {
		digest := fmt.Sprintf("sha256:%x", sha256.Sum256(body))
		switch {
		case etag == s.last.etag && digest == s.last.digest:
		case etag == "" || etag == s.last.etag: // some sources reuse one for a new body
			s.last = dataset{etag: etag, digest: digest, version: digest}
		default:
			s.last = dataset{etag: etag, digest: digest, version: etag}
		}
	}
	d.Version = s.last.version
	if s.last == s.kept {
		d.Unchanged = true
		return d, nil
	}
	value, err := loader.DecodeDataJSON(body)
	if err != nil {
		return d, err
	}
	d.Values = make(map[string]box.Value, len(s.names))
	for _, name := range s.names {
		d.Values[name] = value
	}
	return d, nil
}

// get returns the body and its ETag, or a nil body when the source answers that
// the kept dataset is still current.
func (s *httpSource) get(ctx context.Context) (body []byte, etag string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.url, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Accept", "application/json")
	// A cache on the way must ask the source, or its copy could be older than
	// max_age allows.
	req.Header.Set("Cache-Control", "no-cache")
	if s.token != "" {
		req.Header.Set("Authorization", "Bearer "+s.token)
	}
	if s.kept.etag != "" {
		req.Header.Set("If-None-Match", s.kept.etag)
	}
	resp, err := s.client.RoundTrip(req)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotModified && s.kept.etag != "" {
		return nil, "", nil
	}
	if err := checkStatus(resp.StatusCode); err != nil {
		return nil, "", err
	}
	body, err = io.ReadAll(io.LimitReader(resp.Body, loader.MaxDataFileSize+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(body)) > loader.MaxDataFileSize {
		return nil, "", fmt.Errorf("the dataset is larger than the %d byte limit", loader.MaxDataFileSize)
	}
	return body, resp.Header.Get("ETag"), nil
}
