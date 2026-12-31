// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package ports

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sentrie-sh/sentrie/loader"
	"github.com/sentrie-sh/sentrie/runfile"
	"github.com/sentrie-sh/sentrie/runtime"
)

type gitRequest struct {
	header http.Header
	body   string // decoded
}

// gitServer serves one bare repository with git http-backend.
type gitServer struct {
	s     *PortsTestSuite
	URL   string
	bare  string
	work  string
	env   []string
	mu    sync.Mutex
	seen  []gitRequest
	front func(w http.ResponseWriter, r *http.Request, body string) bool // true: answered
}

func (s *PortsTestSuite) gitServer(initArgs ...string) *gitServer {
	bin, err := exec.LookPath("git")
	if err != nil {
		s.T().Skip("no git command")
	}
	dir := s.T().TempDir()
	// Nothing of this machine's git configuration, and so no signing.
	g := &gitServer{s: s, bare: filepath.Join(dir, "repo.git"), work: filepath.Join(dir, "work"), env: []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid",
	}}
	s.Require().NoError(os.Mkdir(g.work, 0o700))
	g.git(append([]string{"init", "--quiet", "-b", "main"}, initArgs...)...)
	g.run(dir, append([]string{"init", "--quiet", "--bare", "-b", "main", g.bare}, initArgs...)...)
	g.run(g.bare, "config", "uploadpack.allowFilter", "true")

	backend := &cgi.Handler{Path: bin, Args: []string{"http-backend"}, Env: append([]string{
		"GIT_PROJECT_ROOT=" + dir, "GIT_HTTP_EXPORT_ALL=1",
	}, g.env...)}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body := raw
		if r.Header.Get("Content-Encoding") == "gzip" {
			if z, err := gzip.NewReader(bytes.NewReader(raw)); err == nil {
				body, _ = io.ReadAll(z)
			}
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		g.mu.Lock()
		g.seen = append(g.seen, gitRequest{header: r.Header.Clone(), body: string(body)})
		front := g.front
		g.mu.Unlock()
		if front != nil && front(w, r, string(body)) {
			return
		}
		backend.ServeHTTP(w, r)
	}))
	s.T().Cleanup(func() {
		server.CloseClientConnections() // ends the handlers that hang
		server.Close()
	})
	g.URL = server.URL + "/repo.git"
	return g
}

func (g *gitServer) run(dir string, args ...string) string {
	cmd := exec.Command("git", args...)
	cmd.Dir, cmd.Env = dir, g.env
	out, err := cmd.CombinedOutput()
	g.s.Require().NoError(err, "git %v: %s", args, out)
	return strings.TrimSpace(string(out))
}

func (g *gitServer) git(args ...string) string { return g.run(g.work, args...) }

// commit writes the files, commits them on the current branch and pushes every
// branch and tag. It returns the commit.
func (g *gitServer) commit(files map[string]string) string {
	for name, content := range files {
		path := filepath.Join(g.work, name)
		g.s.Require().NoError(os.MkdirAll(filepath.Dir(path), 0o700))
		g.s.Require().NoError(os.WriteFile(path, []byte(content), 0o600))
	}
	g.git("add", "-A")
	g.git("commit", "--quiet", "--allow-empty", "-m", "c")
	g.push()
	return g.git("rev-parse", "HEAD")
}

func (g *gitServer) push() { g.git("push", "--quiet", "--force", g.bare, "refs/*:refs/*") }

func (g *gitServer) setFront(f func(http.ResponseWriter, *http.Request, string) bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.front = f
}

// taken returns the requests since the last call.
func (g *gitServer) requests() []gitRequest {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := g.seen
	g.seen = nil
	return out
}

// commands counts the protocol commands and returns the objects asked for.
func commands(requests []gitRequest) (lsRefs, fetches int, wants []string) {
	for _, r := range requests {
		lsRefs += strings.Count(r.body, "command=ls-refs")
		fetches += strings.Count(r.body, "command=fetch")
		for _, line := range strings.Split(r.body, "\n") {
			if _, id, ok := strings.Cut(line, "want "); ok {
				wants = append(wants, strings.TrimSpace(id))
			}
		}
	}
	return lsRefs, fetches, wants
}

func (s *PortsTestSuite) gitSource(url, ref, path string, auth *runfile.Auth, timeout time.Duration, env map[string]string) *gitSource {
	getenv := os.Getenv
	if env != nil {
		getenv = func(n string) string {
			if v, ok := env[n]; ok {
				return v
			}
			return os.Getenv(n)
		}
	}
	src, err := newGitSource(
		&runfile.Port{URL: url, Ref: ref, Auth: auth, Timeout: runfile.Duration(timeout)},
		&runfile.Bind{Path: path, Data: []string{"a/x", "a/y"}}, getenv)
	s.Require().NoError(err)
	return src
}

func (s *PortsTestSuite) gitLoad(src *gitSource) (runtime.DataDelivery, error) {
	d, err := src.load(s.T().Context())
	src.taken(err == nil)
	return d, err
}

// gets loads and checks the value and the commit.
func (s *PortsTestSuite) gets(src *gitSource, value int, commit string) {
	s.T().Helper()
	d, err := s.gitLoad(src)
	s.Require().NoError(err)
	s.Require().False(d.Unchanged)
	s.Equal(commit, d.Version)
	s.Require().Len(d.Values, 2)
	s.EqualValues(value, d.Values["a/x"].Any())
}

// emptyTMPDIR makes a TMPDIR whose leftovers the returned check reports.
func (s *PortsTestSuite) emptyTMPDIR() func() {
	dir := s.T().TempDir()
	s.T().Setenv("TMPDIR", dir)
	return func() {
		left, err := filepath.Glob(filepath.Join(dir, "sentrie-git-*"))
		s.Require().NoError(err)
		s.Empty(left)
	}
}

func (s *PortsTestSuite) TestGitLoadsAndNotices() {
	g := s.gitServer()
	first := g.commit(map[string]string{"data/x.json": "1", "other.json": "99"})
	src := s.gitSource(g.URL, "main", "data/x.json", nil, 20*time.Second, nil)

	before := time.Now()
	var served time.Time
	g.setFront(func(http.ResponseWriter, *http.Request, string) bool {
		if served.IsZero() {
			served = time.Now()
		}
		return false
	})
	d, err := s.gitLoad(src)
	s.Require().NoError(err)
	s.False(d.At.Before(before))
	s.False(d.At.After(served), "At is before the first request")
	s.Equal(first, d.Version)
	s.EqualValues(1, d.Values["a/y"].Any())
	g.setFront(nil)

	// Only the commit, and then the one file, are asked for.
	requests := g.requests()
	fetched := ""
	for _, r := range requests {
		fetched += r.body
	}
	lsRefs, fetches, wants := commands(requests)
	s.Equal(1, lsRefs)
	s.Equal(2, fetches)
	s.ElementsMatch([]string{first, g.git("rev-parse", "HEAD:data/x.json")}, wants)
	s.Contains(fetched, "000ddeepen 1\n", "no history is asked for")
	s.Equal(1, strings.Count(fetched, "filter blob:none\n"), "the file is asked for without options")

	for range 2 {
		d, err = s.gitLoad(src)
		s.Require().NoError(err)
		s.True(d.Unchanged)
		s.Equal(first, d.Version)
		s.Empty(d.Values)
		lsRefs, fetches, _ = commands(g.requests())
		s.Equal(1, lsRefs)
		s.Zero(fetches, "nothing is fetched for the kept commit")
	}

	second := g.commit(map[string]string{"data/x.json": "2"})
	s.gets(src, 2, second)

	// Not taken by every declaration: the next load sends it all again.
	src.taken(false)
	s.gets(src, 2, second)

	// A failure, then recovery.
	g.setFront(func(w http.ResponseWriter, _ *http.Request, _ string) bool {
		w.WriteHeader(http.StatusInternalServerError)
		return true
	})
	_, err = s.gitLoad(src)
	s.Require().EqualError(err, "the source answered 500")
	g.setFront(nil)
	s.gets(src, 2, second)
}

func (s *PortsTestSuite) TestGitWithoutFilterSupport() {
	g := s.gitServer()
	g.run(g.bare, "config", "uploadpack.allowFilter", "false")
	commit := g.commit(map[string]string{"x.json": "3", "other.json": "99"})
	s.gets(s.gitSource(g.URL, "main", "x.json", nil, 20*time.Second, nil), 3, commit)
}

func (s *PortsTestSuite) TestGitRefs() {
	g := s.gitServer()
	v1 := g.commit(map[string]string{"x.json": "1"})
	g.git("tag", "light")
	g.git("tag", "-a", "-m", "t", "annotated")
	g.git("tag", "both")
	g.git("branch", "both")
	g.git("branch", "x/main")
	g.git("branch", "release/1.2")
	g.push()
	g.git("checkout", "--quiet", "x/main")
	g.commit(map[string]string{"x.json": "5"})
	g.git("checkout", "--quiet", "main")
	v2 := g.commit(map[string]string{"x.json": "2"})
	load := func(ref string) (runtime.DataDelivery, error) {
		return s.gitLoad(s.gitSource(g.URL, ref, "x.json", nil, 20*time.Second, nil))
	}
	for ref, want := range map[string]struct {
		value  int
		commit string
	}{
		"main": {2, v2}, "refs/heads/main": {2, v2}, "light": {1, v1}, "annotated": {1, v1},
		"refs/tags/annotated": {1, v1}, "release/1.2": {1, v1}, "refs/heads/both": {1, v1}, "refs/tags/both": {1, v1},
	} {
		s.Run(ref, func() {
			s.gets(s.gitSource(g.URL, ref, "x.json", nil, 20*time.Second, nil), want.value, want.commit)
		})
	}
	// An annotated tag is at its commit, so the next load has nothing to fetch.
	src := s.gitSource(g.URL, "annotated", "x.json", nil, 20*time.Second, nil)
	s.gets(src, 1, v1)
	g.requests()
	d, err := s.gitLoad(src)
	s.Require().NoError(err)
	s.True(d.Unchanged)
	_, fetches, _ := commands(g.requests())
	s.Zero(fetches)

	_, err = load("both")
	s.EqualError(err, "the repository has both refs/heads/both and refs/tags/both; write the full name in ref")
	_, err = load("nope")
	s.EqualError(err, "the repository has no refs/heads/nope or refs/tags/nope")
	_, err = load("refs/heads/nope")
	s.EqualError(err, "the repository has no refs/heads/nope")
	_, err = load("x")
	s.ErrorContains(err, "the repository has no")

	// Only the branch below a directory is left: it is not "main".
	g.git("checkout", "--quiet", "x/main")
	g.run(g.bare, "update-ref", "-d", "refs/heads/main")
	_, err = load("main")
	s.ErrorContains(err, "the repository has no")
}

func (s *PortsTestSuite) TestGitFiles() {
	g := s.gitServer()
	atLimit := "1" + strings.Repeat(" ", int(loader.MaxDataFileSize)-1)
	s.Require().NoError(os.Symlink("x.json", filepath.Join(g.work, "link")))
	g.commit(map[string]string{
		"x.json": "1", "bad.json": "{", "two.json": "1 2", "at.json": atLimit, "over.json": atLimit + " ",
		"dir/y.json": "4", "run.sh": "7", "a b*?.json": "8",
	})
	s.Require().NoError(os.Chmod(filepath.Join(g.work, "run.sh"), 0o700))
	commit := g.commit(nil)
	s.Require().Contains(g.git("ls-tree", "HEAD", "run.sh"), "100755")
	get := func(path string) (runtime.DataDelivery, error) {
		return s.gitLoad(s.gitSource(g.URL, "main", path, nil, 20*time.Second, nil))
	}
	for path, want := range map[string]int{"at.json": 1, "dir/y.json": 4, "run.sh": 7, "a b*?.json": 8} {
		s.gets(s.gitSource(g.URL, "main", path, nil, 20*time.Second, nil), want, commit)
	}
	for path, want := range map[string]string{
		"nope.json": `commit ` + commit + ` has no file "nope.json"`,
		"*.json":    `has no file "*.json"`,
		"x.json/z":  `has no file "x.json/z"`,
		"dir":       `"dir" in commit ` + commit + ` is not a regular file`,
		"link":      `"link" in commit ` + commit + ` is not a regular file`,
		"over.json": "the dataset is larger than the 16777216 byte limit",
		"bad.json":  "JSON",
		"two.json":  "unexpected content",
	} {
		_, err := get(path)
		s.ErrorContains(err, want, path)
	}
}

const gitPassword = "s3cr3t-pass"

func basicAuth() *runfile.Auth {
	return &runfile.Auth{Basic: &runfile.Basic{User: "bot", Password: &runfile.Secret{Env: "GIT_PW"}}}
}

// demand refuses requests without the header.
func demand(header string) func(http.ResponseWriter, *http.Request, string) bool {
	return func(w http.ResponseWriter, r *http.Request, _ string) bool {
		if r.Header.Get("Authorization") == header {
			return false
		}
		w.Header().Set("WWW-Authenticate", `Basic realm="r"`)
		w.WriteHeader(http.StatusUnauthorized)
		return true
	}
}

func (s *PortsTestSuite) TestGitCredentials() {
	g := s.gitServer()
	commit := g.commit(map[string]string{"x.json": "1"})
	env := map[string]string{"GIT_PW": gitPassword}
	for name, c := range map[string]struct {
		auth   *runfile.Auth
		header string
	}{
		"basic":  {basicAuth(), "Basic " + base64.StdEncoding.EncodeToString([]byte("bot:"+gitPassword))},
		"bearer": {&runfile.Auth{Bearer: &runfile.Secret{Env: "GIT_PW"}}, "Bearer " + gitPassword},
	} {
		s.Run(name, func() {
			g.setFront(demand(c.header))
			g.requests()
			// The fetch of the file by itself carries the header too.
			s.gets(s.gitSource(g.URL, "main", "x.json", c.auth, 20*time.Second, env), 1, commit)
			for _, r := range g.requests() {
				s.Equal([]string{c.header}, r.header.Values("Authorization"))
			}
			_, err := s.gitLoad(s.gitSource(g.URL, "main", "x.json", c.auth, 20*time.Second, map[string]string{"GIT_PW": "wrong-" + gitPassword}))
			s.EqualError(err, "the source answered 401")
		})
	}
	_, err := s.gitLoad(s.gitSource(g.URL, "main", "x.json", nil, 20*time.Second, nil))
	s.EqualError(err, "the source answered 401")

	g.setFront(func(w http.ResponseWriter, _ *http.Request, _ string) bool {
		w.WriteHeader(http.StatusForbidden)
		return true
	})
	_, err = s.gitLoad(s.gitSource(g.URL, "main", "x.json", basicAuth(), 20*time.Second, env))
	s.Require().ErrorContains(err, "403")
	s.NotContains(err.Error(), gitPassword)
	s.NotContains(err.Error(), base64.StdEncoding.EncodeToString([]byte("bot:"+gitPassword)))

	port, bind := &runfile.Port{URL: g.URL, Ref: "main", Auth: basicAuth()}, &runfile.Bind{Path: "x.json"}
	for value, want := range map[string]string{
		"":            "auth: environment variable GIT_PW is not set",
		"q7z\n":       "has a line break or other control character",
		"q7z\r\nX: y": "has a line break or other control character",
		"q7z\x00":     "has a line break or other control character",
	} {
		_, err := newGitSource(port, bind, func(string) string { return value })
		s.Require().ErrorContains(err, want)
		s.NotContains(err.Error(), "q7z")
	}
}

func (s *PortsTestSuite) TestGitRedirectsAreNotFollowed() {
	g, other := s.gitServer(), s.gitServer()
	g.commit(map[string]string{"x.json": "1"})
	for _, code := range []int{301, 302, 307} {
		g.setFront(func(w http.ResponseWriter, r *http.Request, _ string) bool {
			rest := strings.TrimPrefix(r.URL.RequestURI(), "/repo.git")
			http.Redirect(w, r, other.URL+rest, code)
			return true
		})
		_, err := s.gitLoad(s.gitSource(g.URL, "main", "x.json", basicAuth(), 20*time.Second, map[string]string{"GIT_PW": gitPassword}))
		s.Require().EqualError(err, fmt.Sprintf("the source answered %d, and redirects are not followed", code))
	}
	s.Empty(other.requests())
}

// hang answers nothing until the client goes away.
func hang(_ http.ResponseWriter, r *http.Request, _ string) bool {
	<-r.Context().Done()
	return true
}

func (s *PortsTestSuite) TestGitTimeoutAndCancel() {
	const timeout = 700 * time.Millisecond
	type result struct {
		name string
		err  error
		took time.Duration
	}
	// Each source stops at another request, or never stops sending. They run
	// side by side.
	fronts := map[string]func(*gitServer) func(http.ResponseWriter, *http.Request, string) bool{}
	for name, hung := range map[string]int32{"capabilities": 1, "refs": 2, "commit": 3, "file": 4} {
		fronts[name] = func(*gitServer) func(http.ResponseWriter, *http.Request, string) bool {
			var requests atomic.Int32
			return func(w http.ResponseWriter, r *http.Request, body string) bool {
				return requests.Add(1) == hung && hang(w, r, body)
			}
		}
	}
	for name, a := range map[string]struct {
		start, chunk string
		pause        time.Duration
	}{
		// Part of a long packet, byte by byte, and capabilities without end.
		"trickle": {"fff0", "a", 100 * time.Millisecond},
		"endless": {"000eversion 2\n", strings.Repeat("0008abc\n", 512), 10 * time.Millisecond},
	} {
		fronts[name] = func(*gitServer) func(http.ResponseWriter, *http.Request, string) bool {
			return func(w http.ResponseWriter, r *http.Request, _ string) bool {
				_, _ = io.WriteString(w, "001e# service=git-upload-pack\n0000"+a.start)
				for r.Context().Err() == nil {
					if _, err := io.WriteString(w, a.chunk); err != nil {
						break
					}
					w.(http.Flusher).Flush()
					time.Sleep(a.pause)
				}
				return true
			}
		}
	}
	results := make(chan result, len(fronts))
	for name, front := range fronts {
		g := s.gitServer()
		g.commit(map[string]string{"x.json": "1"})
		g.setFront(front(g))
		src := s.gitSource(g.URL, "main", "x.json", nil, timeout, nil)
		go func() {
			start := time.Now()
			_, err := src.load(s.T().Context())
			results <- result{name, err, time.Since(start)}
		}()
	}
	for range fronts {
		res := <-results
		s.EqualError(res.err, "the source did not answer in full within the timeout of 700ms", res.name)
		s.GreaterOrEqual(res.took, timeout, res.name)
		s.Less(res.took, timeout+time.Second, res.name)
	}

	g := s.gitServer()
	ctx, cancel := context.WithCancel(s.T().Context())
	g.setFront(func(w http.ResponseWriter, r *http.Request, body string) bool {
		cancel()
		return hang(w, r, body)
	})
	start := time.Now()
	_, err := s.gitSource(g.URL, "main", "x.json", nil, 10*time.Second, nil).load(ctx)
	s.Require().ErrorIs(err, context.Canceled)
	s.Less(time.Since(start), 3*time.Second)
}

// The value and the version are of the commit that was listed, whatever
// happens to the ref while it is fetched.
func (s *PortsTestSuite) TestGitRefMovesDuringALoad() {
	g := s.gitServer()
	first := g.commit(map[string]string{"x.json": "1"})
	var second string
	g.setFront(func(_ http.ResponseWriter, _ *http.Request, body string) bool {
		if strings.Contains(body, "command=fetch") && second == "" {
			second = g.commit(map[string]string{"x.json": "2"})
		}
		return false
	})
	src := s.gitSource(g.URL, "main", "x.json", nil, 20*time.Second, nil)
	s.gets(src, 1, first)
	s.Require().NotEmpty(second)
	s.gets(src, 2, second)
}

// Go's proxy rules apply, which never send a loopback source to a proxy. Go
// reads the variables once per process, so a child of the test loads.
func (s *PortsTestSuite) TestGitProxy() {
	if url := os.Getenv("SENTRIE_TEST_GIT"); url != "" {
		_, err := s.gitLoad(s.gitSource(url, "main", "x.json", basicAuth(), 20*time.Second, map[string]string{"GIT_PW": gitPassword}))
		s.Require().NoError(err)
		_, err = s.gitLoad(s.gitSource("https://git.invalid/repo.git", "main", "x.json", nil, 5*time.Second, nil))
		s.Require().Error(err)
		return
	}
	g := s.gitServer()
	g.commit(map[string]string{"x.json": "1"})
	var mu sync.Mutex
	var seen []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Method+" "+r.Host)
		mu.Unlock()
		w.WriteHeader(http.StatusBadGateway)
	}))
	s.T().Cleanup(proxy.Close)
	child := exec.Command(os.Args[0], "-test.run=^TestPortsTestSuite$", "-testify.m=^TestGitProxy$")
	child.Env = append(os.Environ(), "SENTRIE_TEST_GIT="+g.URL, "NO_PROXY=", "no_proxy=",
		"HTTP_PROXY="+proxy.URL, "HTTPS_PROXY="+proxy.URL, "http_proxy="+proxy.URL, "https_proxy="+proxy.URL)
	out, err := child.CombinedOutput()
	s.Require().NoError(err, "%s", out)
	mu.Lock()
	defer mu.Unlock()
	s.Equal([]string{"CONNECT git.invalid:443"}, seen)
}

// No git command and nothing of the user's git configuration is used.
func (s *PortsTestSuite) TestGitNeedsNothingOfTheMachine() {
	g := s.gitServer()
	commit := g.commit(map[string]string{"x.json": "1"})
	home := s.T().TempDir()
	s.Require().NoError(os.WriteFile(filepath.Join(home, ".gitconfig"), []byte(
		"[url \"http://bogus.invalid/\"]\n\tinsteadOf = http://127.0.0.1\n[http]\n\textraHeader = X-Leak: gitconfig\n"), 0o600))
	s.Require().NoError(os.WriteFile(filepath.Join(home, ".netrc"), []byte("machine 127.0.0.1 login bot password netrc\n"), 0o600))
	s.T().Setenv("HOME", home)
	s.T().Setenv("XDG_CONFIG_HOME", home)
	s.T().Setenv("PATH", "")
	s.gets(s.gitSource(g.URL, "main", "x.json", nil, 20*time.Second, nil), 1, commit)
	requests := g.requests()
	s.Require().NotEmpty(requests)
	for _, r := range requests {
		s.Empty(r.header.Values("X-Leak"))
		s.Empty(r.header.Values("Authorization"))
	}
}

// A repository may name its objects by SHA-256.
func (s *PortsTestSuite) TestGitSHA256() {
	g := s.gitServer("--object-format=sha256")
	first := g.commit(map[string]string{"d/x.json": "1"})
	s.Require().Len(first, 64)
	src := s.gitSource(g.URL, "main", "d/x.json", nil, 20*time.Second, nil)
	s.gets(src, 1, first)
	d, err := s.gitLoad(src)
	s.Require().NoError(err)
	s.True(d.Unchanged)
	g.git("tag", "-a", "-m", "t", "v1")
	second := g.commit(map[string]string{"d/x.json": "2"})
	s.gets(src, 2, second)
	s.gets(s.gitSource(g.URL, "v1", "d/x.json", nil, 20*time.Second, nil), 1, first)
}

// A tag may point to something that is no commit.
func (s *PortsTestSuite) TestGitTagOfAFile() {
	g := s.gitServer()
	g.commit(map[string]string{"x.json": "1"})
	blob := g.git("rev-parse", "HEAD:x.json")
	g.git("tag", "-a", "-m", "t", "file", blob)
	g.push()
	_, err := s.gitLoad(s.gitSource(g.URL, "file", "x.json", nil, 20*time.Second, nil))
	s.EqualError(err, "object "+blob+" is a blob, not a commit")
}

func (s *PortsTestSuite) TestGitThroughTheLoader() {
	g := s.gitServer()
	first := g.commit(map[string]string{"x.json": `"ex"`, "y.json": "5"})
	exec := s.executor(testPolicy)
	rf := testRunfile(s, "[port.g]\nadapter = \"git\"\nurl = \""+g.URL+"\"\nref = \"main\"\nrefresh = \"1h\"\n"+
		"[bind.x]\nport = \"g\"\npath = \"x.json\"\ndata = [\"a/x\"]\n[bind.y]\nport = \"g\"\npath = \"y.json\"\ndata = [\"a/y\"]\n")
	l, err := New(rf, os.Getenv)
	s.Require().NoError(err)
	s.Require().NoError(l.LoadOnce(s.T().Context(), exec.Data()))
	for rule, want := range map[string]any{"x": "ex", "y": int64(5)} {
		out, err := exec.ExecRule(s.T().Context(), "a", "p", rule, nil)
		s.Require().NoError(err)
		s.Equal(want, out.Decision.Value.Any())
	}
	for _, st := range exec.Data().Status() {
		if st.Name != "a/fixed" {
			s.Equal(first, st.Version, st.Name)
		}
	}
	s.Require().NoError(l.LoadOnce(s.T().Context(), exec.Data()), "unchanged")

	rf.Ports["g"].Auth = &runfile.Auth{Bearer: &runfile.Secret{Env: "NOPE"}}
	_, err = New(rf, func(string) string { return "" })
	s.EqualError(err, "[port.g]: auth: environment variable NOPE is not set")

	rf.Ports["g"].Auth = nil
	s.T().Setenv("PATH", "")
	_, err = New(rf, os.Getenv)
	s.NoError(err)
}

// kept records the answers of a source.
type kept struct {
	next    http.RoundTripper
	answers []*bytes.Buffer
}

func (k *kept) RoundTrip(q *http.Request) (*http.Response, error) {
	resp, err := k.next.RoundTrip(q)
	if err == nil {
		b := &bytes.Buffer{}
		k.answers = append(k.answers, b)
		resp.Body = struct {
			io.Reader
			io.Closer
		}{io.TeeReader(resp.Body, b), resp.Body}
	}
	return resp, err
}

// deltas counts the objects that arrived as a change of another one.
func (s *PortsTestSuite) deltas(answer []byte) (count int) {
	in := newPktReader(bytes.NewReader(answer), maxGitFetch)
	for {
		line, _, err := in.next()
		s.Require().NoError(err)
		if string(line) == "packfile\n" {
			break
		}
	}
	r := bufio.NewReader(&sideband{in: in})
	var unpack packReader
	head := make([]byte, 12)
	_, err := io.ReadFull(r, head)
	s.Require().NoError(err)
	for range binary.BigEndian.Uint32(head[8:]) {
		c, err := r.ReadByte()
		s.Require().NoError(err)
		kind, size := c>>4&7, uint64(c&15)
		for shift := 4; c&0x80 != 0; shift += 7 {
			c, err = r.ReadByte()
			s.Require().NoError(err)
			size |= uint64(c&0x7f) << shift
		}
		if kind == packRefDelta {
			count++
			_, err = r.Discard(20)
			s.Require().NoError(err)
		}
		_, err = unpack.inflate(r, size)
		s.Require().NoError(err)
	}
	return count
}

// A packed repository sends trees and files as changes of others.
func (s *PortsTestSuite) TestGitDeltasOfARealRepository() {
	g := s.gitServer()
	files := map[string]string{}
	var shared strings.Builder
	for i := range 400 {
		fmt.Fprintf(&shared, "\"line %d of the file %x\",\n", i, i*7919)
	}
	for d := range 6 {
		for f := range 60 {
			files[fmt.Sprintf("dir%d/a-rather-long-file-name-%02d.json", d, f)] = fmt.Sprintf("%d", f)
		}
		files[fmt.Sprintf("dir%d/big.json", d)] = fmt.Sprintf("[%s%d]", shared.String(), d)
		files[fmt.Sprintf("dir%d/own.json", d)] = fmt.Sprintf("%d", 1000+d)
	}
	commit := g.commit(files)
	g.run(g.bare, "repack", "-a", "-d", "-f", "--depth=50", "--window=50", "-q")
	for _, filter := range []string{"true", "false"} {
		g.run(g.bare, "config", "uploadpack.allowFilter", filter)
		src := s.gitSource(g.URL, "main", "dir3/big.json", nil, 20*time.Second, nil)
		record := &kept{next: src.client.http}
		src.client.http = record
		remote, err := src.client.connect(s.T().Context())
		s.Require().NoError(err)
		objects, err := remote.fetch(s.T().Context(), commit, maxGitFetch, "deepen 1", "filter blob:none")
		s.Require().NoError(err)
		s.Positive(s.deltas(record.answers[len(record.answers)-1].Bytes()), "filter %s", filter)

		// Every object that the commit has, by the list that git makes.
		args := []string{"rev-list", "--objects", "--no-walk", commit}
		if filter == "true" {
			args = append(args, "--filter=blob:none")
		}
		listed := strings.Split(g.run(g.bare, args...), "\n")
		s.Require().Len(objects, len(listed))
		for _, line := range listed {
			id, _, _ := strings.Cut(line, " ")
			cmd := exec.Command("git", "cat-file", g.run(g.bare, "cat-file", "-t", id), id)
			cmd.Dir, cmd.Env = g.bare, g.env
			want, err := cmd.Output()
			s.Require().NoError(err)
			s.Require().True(bytes.Equal(want, objects[id].data), line)
		}
		for _, path := range []string{"dir3/big.json", "dir5/own.json"} {
			got, err := remote.file(s.T().Context(), commit, path, 1<<20)
			s.Require().NoError(err)
			s.Equal(files[path], string(got))
		}
	}
}
