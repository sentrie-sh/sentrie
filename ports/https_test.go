// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package ports

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"

	"github.com/sentrie-sh/sentrie/loader"
	"github.com/sentrie-sh/sentrie/runtime"
)

// origin is an HTTP server whose answer the test changes.
type origin struct {
	*httptest.Server
	mu       sync.Mutex
	handler  http.HandlerFunc
	requests []*http.Request
}

func (s *PortsTestSuite) origin(h http.HandlerFunc) *origin {
	o := &origin{handler: h}
	o.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		o.mu.Lock()
		o.requests = append(o.requests, r.Clone(context.Background()))
		h := o.handler
		o.mu.Unlock()
		h(w, r)
	}))
	s.T().Cleanup(o.Close)
	return o
}

func (o *origin) answer(h http.HandlerFunc) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.handler = h
}

func (o *origin) last() *http.Request {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.requests[len(o.requests)-1]
}

func (o *origin) count() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.requests)
}

// serve answers body with an ETag, if any, and 304 when the request has it.
func serve(etag, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if etag != "" {
			w.Header().Set("ETag", etag)
			if r.Header.Get("If-None-Match") == etag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
		}
		_, _ = io.WriteString(w, body)
	}
}

func status(code int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }
}

func (s *PortsTestSuite) source(url, token string) *httpSource {
	return newHTTPSource(url, token, 10*time.Second, []string{"a/x", "a/y"})
}

func (s *PortsTestSuite) load(src *httpSource) (runtime.DataDelivery, error) {
	d, err := src.load(s.T().Context())
	src.taken(err == nil)
	return d, err
}

func digestOf(body string) string { return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(body))) }

func (s *PortsTestSuite) TestRequestHeaders() {
	o := s.origin(serve("", "1"))
	_, err := s.load(s.source(o.URL+"/teams?full=1", "secret-token"))
	s.Require().NoError(err)
	req := o.last()
	s.Equal(http.MethodGet, req.Method)
	s.Equal("/teams?full=1", req.URL.RequestURI())
	s.Equal("application/json", req.Header.Get("Accept"))
	s.Equal("no-cache", req.Header.Get("Cache-Control"))
	s.Equal("Bearer secret-token", req.Header.Get("Authorization"))
	s.Empty(req.Header.Get("If-None-Match"))

	_, err = s.load(s.source(o.URL, ""))
	s.Require().NoError(err)
	s.NotContains(o.last().Header, "Authorization")
}

func (s *PortsTestSuite) TestNewValueAndUnchanged() {
	for _, etag := range []string{`"v1"`, ""} {
		s.Run("etag "+etag, func() {
			o := s.origin(serve(etag, `{"n":1}`))
			src := s.source(o.URL, "")
			version := etag
			if etag == "" {
				version = digestOf(`{"n":1}`)
			}

			before := time.Now()
			first, err := s.load(src)
			s.Require().NoError(err)
			s.False(first.Unchanged)
			s.Equal(version, first.Version)
			s.Require().Len(first.Values, 2)
			s.Equal(first.Values["a/x"], first.Values["a/y"])
			s.False(first.At.Before(before))

			again, err := s.load(src)
			s.Require().NoError(err)
			s.True(again.Unchanged)
			s.Equal(version, again.Version)
			s.Empty(again.Values)
			s.True(again.At.After(first.At))
			s.Equal(etag, o.last().Header.Get("If-None-Match"))

			// A second time, so that a 304 did not forget what is kept.
			again, err = s.load(src)
			s.Require().NoError(err)
			s.True(again.Unchanged)
			s.Equal(version, again.Version)

			o.answer(serve("", `{"n":2}`))
			changed, err := s.load(src)
			s.Require().NoError(err)
			s.False(changed.Unchanged)
			s.Equal(digestOf(`{"n":2}`), changed.Version)
			s.Len(changed.Values, 2)
		})
	}
}

func (s *PortsTestSuite) TestANewETagForTheSameBodyIsANewVersion() {
	o := s.origin(serve(`"v1"`, "1"))
	src := s.source(o.URL, "")
	_, err := s.load(src)
	s.Require().NoError(err)
	o.answer(serve(`"v2"`, "1"))
	d, err := s.load(src)
	s.Require().NoError(err)
	s.False(d.Unchanged)
	s.Equal(`"v2"`, d.Version)
}

func (s *PortsTestSuite) TestAtIsTakenBeforeTheRequest() {
	var served time.Time
	o := s.origin(func(w http.ResponseWriter, _ *http.Request) {
		served = time.Now()
		_, _ = io.WriteString(w, "1")
	})
	d, err := s.load(s.source(o.URL, ""))
	s.Require().NoError(err)
	s.False(d.At.After(served))
}

func (s *PortsTestSuite) TestFailures() {
	gz := func(text []byte) http.HandlerFunc {
		var b bytes.Buffer
		w := gzip.NewWriter(&b)
		_, _ = w.Write(text)
		_ = w.Close()
		return func(rw http.ResponseWriter, _ *http.Request) {
			rw.Header().Set("Content-Encoding", "gzip")
			_, _ = rw.Write(b.Bytes())
		}
	}
	big := bytes.Repeat([]byte(" "), int(loader.MaxDataFileSize)+1)
	big[0] = '1'
	const tooBig = "the dataset is larger than the 16777216 byte limit"
	for name, c := range map[string]struct {
		handler http.HandlerFunc
		want    string
	}{
		"401":                {status(401), "the source answered 401"},
		"500":                {status(500), "the source answered 500"},
		"204":                {status(204), "the source answered 204"},
		"304 nobody asked":   {status(304), "the source answered 304"},
		"oversize":           {serve("", string(big)), tooBig},
		"oversize once open": {gz(big), tooBig},
		"bad JSON":           {serve("", `{"a":`), "JSON"},
		"empty body":         {serve("", ""), "JSON"},
		"trailing":           {serve("", `{} {}`), "unexpected content"},
		"huge headers": {func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("X-Big", strings.Repeat("a", 128<<10))
		}, "server response headers exceeded"},
	} {
		s.Run(name, func() {
			o := s.origin(c.handler)
			d, err := s.load(s.source(o.URL+"/p?key=hunter2", "secret-token"))
			s.Require().ErrorContains(err, c.want)
			s.Empty(d.Values)
			s.False(d.Unchanged)
			s.NotContains(err.Error(), "hunter2")
			s.NotContains(err.Error(), "secret-token")
		})
	}

	s.Run("the limit itself", func() {
		o := s.origin(serve("", string(big[:loader.MaxDataFileSize])))
		_, err := s.load(s.source(o.URL, ""))
		s.NoError(err)
	})
	s.Run("gzip", func() {
		o := s.origin(gz([]byte(`[1]`)))
		d, err := s.load(s.source(o.URL, ""))
		s.Require().NoError(err)
		s.Equal([]any{float64(1)}, d.Values["a/x"].Any())
		s.Equal(digestOf(`[1]`), d.Version)
	})
	for name, token := range map[string]string{"refused": "secret-token", "token with a newline": "secret-token\n"} {
		s.Run(name, func() {
			o := s.origin(serve("", "1"))
			url := o.URL + "/p?key=hunter2"
			if name == "refused" {
				o.Close()
			}
			_, err := s.load(s.source(url, token))
			s.Require().Error(err)
			s.NotContains(err.Error(), "hunter2")
			s.NotContains(err.Error(), "secret-token")
		})
	}
}

func (s *PortsTestSuite) TestRedirectsAreNotFollowed() {
	target := s.origin(serve("", "1"))
	for _, code := range []int{301, 302, 303, 307, 308} {
		o := s.origin(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target.URL, code)
		})
		_, err := s.load(s.source(o.URL, "secret-token"))
		s.EqualError(err, fmt.Sprintf("the source answered %d, and redirects are not followed", code))
	}
	s.Zero(target.count(), "nothing, the token included, goes to the other address")

	o := s.origin(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", "://hunter2%zz")
		w.WriteHeader(http.StatusFound)
	})
	_, err := s.load(s.source(o.URL, ""))
	s.EqualError(err, "the source answered 302, and redirects are not followed")
}

func (s *PortsTestSuite) TestTimeout() {
	hang := func(flush bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if flush {
				_, _ = io.WriteString(w, "[1,")
				w.(http.Flusher).Flush()
			}
			<-r.Context().Done()
		}
	}
	for name, flush := range map[string]bool{"in the headers": false, "in the body": true} {
		s.Run(name, func() {
			o := s.origin(hang(flush))
			src := newHTTPSource(o.URL, "", 200*time.Millisecond, []string{"a/x"})
			_, err := s.load(src)
			s.EqualError(err, "the source did not answer in full within the timeout of 200ms")
		})
	}
	s.Run("the caller stops first", func() {
		o := s.origin(hang(false))
		ctx, cancel := context.WithCancel(s.T().Context())
		o.answer(func(_ http.ResponseWriter, r *http.Request) {
			cancel()
			<-r.Context().Done()
		})
		_, err := s.source(o.URL, "").load(ctx)
		s.ErrorIs(err, context.Canceled)
	})
}

// Some sources reuse an ETag for a new body: the digest then names the version,
// also when a load has failed in between.
func (s *PortsTestSuite) TestAReusedETagWithANewBody() {
	always := func(body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("ETag", `"same"`)
			_, _ = io.WriteString(w, body)
		}
	}
	for name, failure := range map[string]bool{"straight on": false, "after a failure": true} {
		s.Run(name, func() {
			o := s.origin(always("1"))
			src := s.source(o.URL, "")
			fail := func() {
				if failure {
					o.answer(status(500))
					_, err := s.load(src)
					s.Require().Error(err)
				}
			}
			get := func(body, version string, unchanged bool) {
				o.answer(always(body))
				d, err := s.load(src)
				s.Require().NoError(err)
				s.Equal(version, d.Version)
				s.Equal(unchanged, d.Unchanged)
				if !unchanged {
					s.Require().Contains(d.Values, "a/x")
					s.Equal(body, fmt.Sprint(d.Values["a/x"].Any()))
				}
			}
			get("1", `"same"`, false)
			fail()
			// The same body is delivered in full after a failure only.
			get("1", `"same"`, !failure)
			fail()
			get("2", digestOf("2"), false)
			fail()
			get("2", digestOf("2"), !failure)
		})
	}
}

// A failed load forgets the ETag: the next one gets the whole dataset.
func (s *PortsTestSuite) TestAFailureDropsTheKeptDataset() {
	o := s.origin(serve(`"v1"`, "1"))
	src := s.source(o.URL, "")
	_, err := s.load(src)
	s.Require().NoError(err)
	o.answer(status(500))
	_, err = s.load(src)
	s.Require().Error(err)
	o.answer(serve(`"v1"`, "1"))
	d, err := s.load(src)
	s.Require().NoError(err)
	s.Empty(o.last().Header.Get("If-None-Match"))
	s.False(d.Unchanged)
	s.Len(d.Values, 2)
}

// Only some declarations take version 2; the source then goes back to 1. All of
// them must end on it.
func (s *PortsTestSuite) TestPartlyAcceptedVersionThenBack() {
	for name, etags := range map[string][2]string{"with etags": {`"v1"`, `"v2"`}, "without": {"", ""}} {
		s.Run(name, func() {
			exec := s.executor(`namespace a
data x
data y: number
policy p {
  rule both = [data x, data y]
  export decision of both
}
`)
			o := s.origin(serve(etags[0], "1"))
			f := &feed{bind: "b", data: []string{"a/x", "a/y"}, source: s.source(o.URL, "")}
			both := func() string {
				out, err := exec.ExecRule(s.T().Context(), "a", "p", "both", nil)
				s.Require().NoError(err)
				return fmt.Sprint(out.Decision.Value.Any())
			}
			get := func() error {
				_, err := f.fetch(s.T().Context(), exec.Data(), func() {})
				return err
			}
			s.Require().NoError(get())
			s.Equal("[1 1]", both())

			o.answer(serve(etags[1], `"two"`))
			s.Require().ErrorContains(get(), "a/y")
			s.Equal("[two 1]", both())

			o.answer(serve(etags[0], "1"))
			s.Require().NoError(get())
			s.Equal("[1 1]", both())
		})
	}
}
