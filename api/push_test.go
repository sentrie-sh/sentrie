// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/sentrie-sh/sentrie/ports"
	"github.com/sentrie-sh/sentrie/runfile"
	runtimepkg "github.com/sentrie-sh/sentrie/runtime"
)

const pushAPIRunfile = `
[port.one]
adapter = "push"
auth = { bearer = { env = "ONE" } }
max_body = "1KB"
[port.two]
adapter = "push"
auth = { bearer = { env = "TWO" } }
[bind.x]
port = "one"
data = ["data/api/x"]
[bind."teams/a b%2F"]
port = "one"
data = ["data/api/y"]
[bind.other]
port = "two"
data = ["data/api/z"]
`

type pushServer struct {
	exec     runtimepkg.Executor
	decision *HTTPAPI
	handler  http.Handler // the data routes
	server   *httptest.Server
	served   chan struct{} // one value per finished request
}

func (s *APITestSuite) pushServer() *pushServer {
	decision, exec, _ := s.dataAPI(`namespace data/api
data x: dict[number]
data y
data z
policy p {
  rule x = data x
  rule y = data y
  export decision of x
  export decision of y
}
`)
	rf, err := runfile.Parse([]byte(pushAPIRunfile))
	s.Require().NoError(err)
	receiver, err := ports.NewReceiver(rf, func(n string) string { return "tok-" + n }, exec.Data())
	s.Require().NoError(err)
	p := &pushServer{exec: exec, decision: decision, handler: NewDataAPI(receiver).routes(), served: make(chan struct{}, 100)}
	p.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.handler.ServeHTTP(w, r)
		p.served <- struct{}{}
	}))
	s.T().Cleanup(p.server.Close)
	return p
}

func (p *pushServer) version(name string) string {
	for _, st := range p.exec.Data().Status() {
		if st.Name == name {
			return st.Version
		}
	}
	return "?"
}

// countedReader records whether it was read.
type countedReader struct {
	r    io.Reader
	read atomic.Bool
}

func (c *countedReader) Read(b []byte) (int, error) {
	c.read.Store(true)
	return c.r.Read(b)
}

func (s *APITestSuite) send(p *pushServer, method, path, authorization string, body io.Reader, length int64) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, body)
	req.ContentLength = length
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	rec := httptest.NewRecorder()
	p.handler.ServeHTTP(rec, req)
	return rec
}

func (s *APITestSuite) write(p *pushServer, method, path, body string) *httptest.ResponseRecorder {
	return s.send(p, method, path, "Bearer tok-ONE", strings.NewReader(body), int64(len(body)))
}

func (s *APITestSuite) problem(rec *httptest.ResponseRecorder, status int, title, detail string) {
	s.T().Helper()
	s.Require().Equal(status, rec.Code, rec.Body.String())
	s.Equal("application/problem+json", rec.Header().Get("Content-Type"))
	var doc map[string]any
	s.Require().NoError(json.Unmarshal(rec.Body.Bytes(), &doc), rec.Body.String())
	s.Equal(fmt.Sprintf("https://sentrie.sh/problems/%d", status), doc["type"])
	s.Equal(title, doc["title"])
	s.EqualValues(status, doc["status"])
	s.Contains(doc["detail"], detail)
	s.NotEmpty(doc["instance"])
	s.NotContains(rec.Body.String(), "tok-")
}

func (s *APITestSuite) TestDataAPIAnswers() {
	p := s.pushServer()
	s.problem(s.write(p, "PATCH", "/data/x", `{}`), http.StatusConflict, "No Dataset Yet", "PUT")
	s.problem(s.write(p, "DELETE", "/data/x/a", ""), http.StatusConflict, "No Dataset Yet", "PUT")
	s.problem(s.write(p, "PUT", "/data/x", `{`), http.StatusBadRequest, "Invalid JSON", "malformed dataset")
	s.problem(s.write(p, "PUT", "/data/x", `{"a":"one"}`), http.StatusUnprocessableEntity, "Dataset Rejected", "data/api/x")
	s.problem(s.write(p, "PUT", "/data/nope", `{}`), http.StatusNotFound, "Unknown Bind", "no such bind")
	s.problem(s.write(p, "PUT", "/data/other", `{}`), http.StatusNotFound, "Unknown Bind", "no such bind")

	rec := s.write(p, "PUT", "/data/x", `{"a":1}`)
	s.Require().Equal(http.StatusOK, rec.Code, rec.Body.String())
	s.Equal("application/json", rec.Header().Get("Content-Type"))
	s.JSONEq(`{"bind":"x","version":"1"}`, rec.Body.String())
	s.Empty(rec.Header().Get("WWW-Authenticate"))
	rec = s.write(p, "PATCH", "/data/x", `{"b":2}`)
	s.JSONEq(`{"bind":"x","version":"2"}`, rec.Body.String())
	rec = s.write(p, "DELETE", "/data/x/b", "")
	s.JSONEq(`{"bind":"x","version":"3"}`, rec.Body.String())
	s.problem(s.write(p, "PATCH", "/data/x", `[1]`), http.StatusBadRequest, "Invalid JSON", "PATCH takes a JSON object")

	s.Require().Equal(http.StatusOK, s.send(p, "PUT", "/data/other", "bearer tok-TWO", strings.NewReader(`[1]`), 3).Code, "any case of the scheme")
	s.problem(s.send(p, "PATCH", "/data/other", "Bearer tok-TWO", strings.NewReader(`{}`), 2), http.StatusConflict, "Dataset Has No Keys", "not a JSON object")

	for _, authorization := range []string{"", "Bearer", "Bearer ", "Bearer bad", "tok-ONE", "Basic tok-ONE", "Bearer  tok-ONE", "Bearer tok-ONE x"} {
		for _, method := range []string{"PUT", "PATCH", "DELETE"} {
			path := "/data/x"
			if method == "DELETE" {
				path += "/a"
			}
			body := &countedReader{r: strings.NewReader(`{}`)}
			rec := s.send(p, method, path, authorization, body, 2)
			s.problem(rec, http.StatusUnauthorized, "Unauthorized", "bearer token")
			s.Equal("Bearer", rec.Header().Get("WWW-Authenticate"))
			s.False(body.read.Load(), "read before the token was checked")
		}
	}
	body := &countedReader{r: strings.NewReader(`{}`)}
	s.Equal(http.StatusNotFound, s.send(p, "PUT", "/data/other", "Bearer tok-ONE", body, 2).Code)
	s.False(body.read.Load())
	s.Equal("3", p.version("data/api/x"))
}

func (s *APITestSuite) TestDataAPIBodyLimit() {
	p := s.pushServer()
	atLimit := `{"a":1` + strings.Repeat(" ", 1000-7) + `}`
	over := atLimit + " "
	const detail = "larger than the port's limit of 1000 bytes"

	s.Equal(http.StatusOK, s.write(p, "PUT", "/data/x", atLimit).Code)
	body := &countedReader{r: strings.NewReader(over)}
	s.problem(s.send(p, "PUT", "/data/x", "Bearer tok-ONE", body, int64(len(over))), http.StatusRequestEntityTooLarge, "Request Body Too Large", detail)
	s.False(body.read.Load(), "a declared size is refused unread")

	s.Equal(http.StatusOK, s.send(p, "PUT", "/data/x", "Bearer tok-ONE", strings.NewReader(atLimit), -1).Code)
	for _, method := range []string{"PUT", "PATCH"} {
		s.problem(s.send(p, method, "/data/x", "Bearer tok-ONE", strings.NewReader(over), -1), http.StatusRequestEntityTooLarge, "Request Body Too Large", detail)
	}
	s.Equal("2", p.version("data/api/x"))

	// The other port has the default limit, far above the decision API's own.
	big := `"` + strings.Repeat("a", 2<<20) + `"`
	s.Equal(http.StatusOK, s.send(p, "PUT", "/data/other", "Bearer tok-TWO", strings.NewReader(big), int64(len(big))).Code)
}

func (s *APITestSuite) TestDataAPIEscapedNames() {
	p := s.pushServer()
	do := func(method, path, body string) (int, string) {
		req, err := http.NewRequest(method, p.server.URL+path, strings.NewReader(body))
		s.Require().NoError(err)
		req.Header.Set("Authorization", "Bearer tok-ONE")
		resp, err := p.server.Client().Do(req)
		s.Require().NoError(err)
		defer func() { _ = resp.Body.Close() }()
		out, err := io.ReadAll(resp.Body)
		s.Require().NoError(err)
		return resp.StatusCode, string(out)
	}
	const bind = "teams/a b%2F"
	code, out := do("PUT", "/data/"+url.PathEscape(bind), `{}`)
	s.Require().Equal(http.StatusOK, code, out)
	s.JSONEq(`{"bind":"teams/a b%2F","version":"1"}`, out)

	keys := []string{"a/b", "a%2Fb", "..", ".", "a b", "?q#f", "é", "%", "plain"}
	set := map[string]int{"a": 1, "b": 2}
	for _, key := range keys {
		set[key] = 1
	}
	all, err := json.Marshal(set)
	s.Require().NoError(err)
	code, out = do("PATCH", "/data/"+url.PathEscape(bind), string(all))
	s.Require().Equal(http.StatusOK, code, out)
	for _, key := range keys {
		escaped := strings.ReplaceAll(url.PathEscape(key), ".", "%2E")
		code, out = do("DELETE", "/data/"+url.PathEscape(bind)+"/"+escaped, "")
		s.Require().Equal(http.StatusOK, code, "%q: %s", key, out)
		delete(set, key)
		got, err := p.exec.ExecRule(s.T().Context(), "data/api", "p", "y", nil)
		s.Require().NoError(err)
		s.Len(got.Decision.Value.Any(), len(set), "%q removed exactly itself", key)
	}
	// An unescaped slash is another path.
	code, _ = do("DELETE", "/data/"+url.PathEscape(bind)+"/a/b", "")
	s.Equal(http.StatusNotFound, code)
}

func (s *APITestSuite) TestDataAPIServesNothingElse() {
	p := s.pushServer()
	for _, c := range []struct {
		method, path string
		status       int
	}{
		{"GET", "/data/x", http.StatusMethodNotAllowed},
		{"POST", "/data/x", http.StatusMethodNotAllowed},
		{"DELETE", "/data/x", http.StatusMethodNotAllowed},
		{"PUT", "/data/x/a", http.StatusMethodNotAllowed},
		{"PUT", "/data", http.StatusNotFound},
		{"PUT", "/data/", http.StatusNotFound},
		{"DELETE", "/data/x/", http.StatusNotFound},
		{"GET", "/health", http.StatusNotFound},
		{"GET", "/health/deep", http.StatusNotFound},
		{"POST", "/decision/data/api/p/x", http.StatusNotFound},
	} {
		rec := s.write(p, c.method, c.path, `{}`)
		s.Equal(c.status, rec.Code, "%s %s", c.method, c.path)
	}
	decisions := p.decision.routes()
	for _, method := range []string{"PUT", "PATCH", "DELETE"} {
		req := httptest.NewRequest(method, "/data/x", strings.NewReader(`{}`))
		req.Header.Set("Authorization", "Bearer tok-ONE")
		rec := httptest.NewRecorder()
		decisions.ServeHTTP(rec, req)
		s.Equal(http.StatusNotFound, rec.Code, method)
	}
	s.Equal("", p.version("data/api/x"))
}

func (s *APITestSuite) TestDataAPIClientsOverTheWire() {
	p := s.pushServer()
	dial := func(head string) (net.Conn, *bufio.Reader) {
		conn, err := net.Dial("tcp", p.server.Listener.Addr().String())
		s.Require().NoError(err)
		s.T().Cleanup(func() { _ = conn.Close() }) // or the server's Close waits for it
		s.Require().NoError(conn.SetDeadline(time.Now().Add(10 * time.Second)))
		_, err = io.WriteString(conn, "PUT /data/x HTTP/1.1\r\nHost: h\r\n"+head+"\r\n")
		s.Require().NoError(err)
		return conn, bufio.NewReader(conn)
	}

	// Without a token the server does not even ask for the body.
	conn, r := dial("Content-Length: 500\r\nExpect: 100-continue\r\n")
	line, err := r.ReadString('\n')
	s.Require().NoError(err)
	s.Contains(line, "401")
	s.Require().NoError(conn.Close())
	<-p.served

	// Nor does it wait for one that is announced and never sent.
	conn, r = dial("Content-Length: 500\r\n")
	s.Require().NoError(conn.SetDeadline(time.Now().Add(3 * time.Second)))
	line, err = r.ReadString('\n')
	s.Require().NoError(err)
	s.Contains(line, "401")
	s.Require().NoError(conn.Close())
	<-p.served

	conn, r = dial("Authorization: Bearer tok-ONE\r\nTransfer-Encoding: chunked\r\n")
	_, err = io.WriteString(conn, "zz\r\n")
	s.Require().NoError(err)
	line, err = r.ReadString('\n')
	s.Require().NoError(err)
	s.Contains(line, "400", "a body that cannot be read")
	s.Require().NoError(conn.Close())
	<-p.served

	// A writer that goes away part way changes nothing, even when what it
	// sent is a document.
	for _, partial := range []string{
		"Content-Length: 100\r\n\r\n{\"a\":1}",
		"Transfer-Encoding: chunked\r\n\r\n7\r\n{\"a\":1}\r\n",
	} {
		framing, sent, _ := strings.Cut(partial, "\r\n\r\n")
		conn, _ := dial("Authorization: Bearer tok-ONE\r\n" + framing + "\r\n")
		_, err := io.WriteString(conn, sent)
		s.Require().NoError(err)
		s.Require().NoError(conn.Close())
		<-p.served
		s.Equal("", p.version("data/api/x"), framing)
	}
	s.Equal(http.StatusOK, s.write(p, "PUT", "/data/x", `{}`).Code, "the bind is not left locked")
}
