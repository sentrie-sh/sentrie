// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package ports

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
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
	clean := s.emptyTMPDIR()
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
	s.Equal(2, lsRefs, "ls-remote, and the fetch of the commit")
	s.Equal(2, fetches)
	s.ElementsMatch([]string{first, g.git("rev-parse", "HEAD:data/x.json")}, wants)
	s.Contains(fetched, "000cdeepen 1", "no history is asked for")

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
	s.Require().ErrorContains(err, "git ls-remote: ")
	g.setFront(nil)
	s.gets(src, 2, second)
	clean()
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
	clean := s.emptyTMPDIR()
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
	clean()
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
			s.EqualError(err, "the source asks for credentials, or does not accept those of the port")
		})
	}
	_, err := s.gitLoad(s.gitSource(g.URL, "main", "x.json", nil, 20*time.Second, nil))
	s.EqualError(err, "the source asks for credentials, or does not accept those of the port")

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
		s.Require().ErrorContains(err, "git ls-remote: ")
		s.NotContains(err.Error(), gitPassword)
	}
	s.Empty(other.requests())
}

// processes lists the command lines that mention text.
func (s *PortsTestSuite) processes(text string) []string {
	out, err := exec.Command("ps", "-axww", "-o", "command=").Output()
	s.Require().NoError(err)
	var found []string
	for _, line := range strings.Split(string(out), "\n") {
		if strings.Contains(line, text) {
			found = append(found, line)
		}
	}
	return found
}

func (s *PortsTestSuite) TestGitTimeoutAndCancel() {
	clean := s.emptyTMPDIR()
	const timeout = 700 * time.Millisecond
	type result struct {
		name, url string
		err       error
		took      time.Duration
		arguments chan []string // the command lines seen while it hung
	}
	// Each hangs at another step: the listing, the fetch, and the file. They
	// run side by side; hung is the number of the fetch command that hangs.
	steps := map[string]int{"listing": 0, "fetch": 1, "file": 2}
	results := make(chan *result, len(steps))
	for name, hung := range steps {
		g := s.gitServer()
		g.commit(map[string]string{"x.json": "1"})
		res := &result{name: name, url: g.URL, arguments: make(chan []string, 1)}
		var once sync.Once
		fetches := 0
		g.setFront(func(_ http.ResponseWriter, r *http.Request, body string) bool {
			if hung > 0 {
				if !strings.Contains(body, "command=fetch") {
					return false
				}
				g.mu.Lock()
				fetches++
				n := fetches
				g.mu.Unlock()
				if n != hung {
					return false
				}
			}
			once.Do(func() {
				out, _ := exec.Command("ps", "-axww", "-o", "command=").Output()
				var lines []string
				for _, line := range strings.Split(string(out), "\n") {
					if strings.Contains(line, g.URL) {
						lines = append(lines, line)
					}
				}
				res.arguments <- lines
			})
			<-r.Context().Done()
			return true
		})
		src := s.gitSource(g.URL, "main", "x.json", basicAuth(), timeout, map[string]string{"GIT_PW": gitPassword})
		go func() {
			start := time.Now()
			_, res.err = src.load(s.T().Context())
			res.took = time.Since(start)
			results <- res
		}()
	}
	for range steps {
		res := <-results
		s.EqualError(res.err, "the source did not answer in full within the timeout of 700ms", res.name)
		s.GreaterOrEqual(res.took, timeout, res.name)
		s.Less(res.took, timeout+2*time.Second, res.name)
		var arguments []string
		select {
		case arguments = <-res.arguments:
		default:
		}
		s.NotEmpty(arguments, res.name)
		for _, line := range arguments {
			s.NotContains(line, gitPassword)
			s.NotContains(line, base64.StdEncoding.EncodeToString([]byte("bot:"+gitPassword)))
		}
		// What git started for the network ends by itself.
		s.Eventually(func() bool { return len(s.processes(res.url)) == 0 }, 6*time.Second, 100*time.Millisecond, res.name)
	}

	g := s.gitServer()
	ctx, cancel := context.WithCancel(s.T().Context())
	g.setFront(func(_ http.ResponseWriter, r *http.Request, _ string) bool {
		cancel()
		<-r.Context().Done()
		return true
	})
	start := time.Now()
	_, err := s.gitSource(g.URL, "main", "x.json", nil, 10*time.Second, nil).load(ctx)
	s.Require().Error(err)
	s.Less(time.Since(start), 3*time.Second)
	s.NotContains(err.Error(), "within the timeout")
	clean()
}

// The version is that of the commit that was fetched, not of the one that the
// ref was at when it was listed.
func (s *PortsTestSuite) TestGitRefMovesDuringALoad() {
	g := s.gitServer()
	g.commit(map[string]string{"x.json": "1"})
	var second string
	listings := 0
	g.setFront(func(_ http.ResponseWriter, _ *http.Request, body string) bool {
		if strings.Contains(body, "command=ls-refs") {
			if listings++; listings == 2 { // the one of the fetch
				second = g.commit(map[string]string{"x.json": "2"})
			}
		}
		return false
	})
	d, err := s.gitLoad(s.gitSource(g.URL, "main", "x.json", nil, 20*time.Second, nil))
	s.Require().NoError(err)
	s.Require().NotEmpty(second)
	s.Equal(second, d.Version)
	s.EqualValues(2, d.Values["a/x"].Any())
}

// An http source is on this machine: a proxy would be handed the request,
// credentials included.
func (s *PortsTestSuite) TestGitProxy() {
	g := s.gitServer()
	commit := g.commit(map[string]string{"x.json": "1"})
	var seen atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		seen.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	s.T().Cleanup(proxy.Close)
	env := map[string]string{"GIT_PW": gitPassword, "NO_PROXY": "", "no_proxy": ""}
	for _, name := range []string{"http_proxy", "HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy"} {
		env[name] = proxy.URL
	}
	// localhost, which unlike a loopback address some proxy code does not skip.
	url := strings.Replace(g.URL, "127.0.0.1", "localhost", 1)
	s.gets(s.gitSource(url, "main", "x.json", basicAuth(), 20*time.Second, env), 1, commit)
	s.Zero(seen.Load())

	env["NO_PROXY"], env["no_proxy"] = "a.invalid", "b.invalid"
	src := s.gitSource("https://git.invalid/repo.git", "main", "x.json", nil, time.Second, env)
	for _, name := range []string{"HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy"} {
		s.Contains(src.env, name+"="+env[name])
	}
}

// A source that keeps sending is never slow enough for git to give up, so the
// processes that git started have to be ended with it.
func (s *PortsTestSuite) TestGitTimeoutEndsTheDownload() {
	if goruntime.GOOS == "windows" {
		s.T().Skip("only git itself is killed here")
	}
	clean := s.emptyTMPDIR()
	answers := map[string]struct {
		chunk string
		pause time.Duration
	}{
		"trickle": {"a", 200 * time.Millisecond},
		"endless": {strings.Repeat("a", 4096), 10 * time.Millisecond},
	}
	var wg sync.WaitGroup
	for name, a := range answers {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
			_, _ = io.WriteString(w, "001e# service=git-upload-pack\n0000fff0")
			for r.Context().Err() == nil {
				if _, err := io.WriteString(w, a.chunk); err != nil {
					return
				}
				w.(http.Flusher).Flush()
				time.Sleep(a.pause)
			}
		}))
		s.T().Cleanup(func() {
			server.CloseClientConnections()
			server.Close()
		})
		url := server.URL + "/repo.git"
		src := s.gitSource(url, "main", "x.json", nil, time.Second, nil)
		wg.Go(func() {
			_, err := src.load(s.T().Context())
			s.ErrorContains(err, "within the timeout of 1s", name)
			s.Eventually(func() bool { return len(s.processes(url)) == 0 }, 300*time.Millisecond, 20*time.Millisecond, name)
		})
	}
	wg.Wait()
	clean()
}

func (s *PortsTestSuite) TestGitWaitAfterCancel() {
	dir := s.T().TempDir()
	s.T().Setenv("TMPDIR", dir)
	asked := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case asked <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	}))
	s.T().Cleanup(func() {
		server.CloseClientConnections()
		server.Close()
	})
	s.quiet()
	exec := s.executor(testPolicy)
	l, err := New(testRunfile(s, "[port.g]\nadapter = \"git\"\nurl = \""+server.URL+"\"\nref = \"main\"\nrefresh = \"1h\"\n"+
		"[bind.x]\nport = \"g\"\npath = \"x.json\"\ndata = [\"a/x\"]\n[bind.y]\nport = \"g\"\npath = \"y.json\"\ndata = [\"a/y\"]\n"), os.Getenv)
	s.Require().NoError(err)
	ctx, cancel := context.WithCancel(s.T().Context())
	l.Start(ctx, exec.Data())
	<-asked
	left := func() []string {
		found, err := filepath.Glob(filepath.Join(dir, "sentrie-git-*"))
		s.Require().NoError(err)
		return found
	}
	s.Require().Eventually(func() bool { return len(left()) == 2 }, 5*time.Second, 10*time.Millisecond)
	start := time.Now()
	cancel()
	l.Wait()
	s.Empty(left())
	s.Less(time.Since(start), 3*time.Second)
}

func (s *PortsTestSuite) TestGitErrorText() {
	failed := errors.New("exit status 128")
	s.EqualError(gitError("fetch", failed, " \n"), "git fetch: exit status 128")
	s.EqualError(gitError("fetch", failed, "fatal: no\n  such\tthing\n"), "git fetch: fatal: no such thing")
	long := gitError("fetch", failed, strings.Repeat("a", 499)+"é"+strings.Repeat("b", 100))
	s.EqualError(long, "git fetch: "+strings.Repeat("a", 499))
}

// Nothing of the machine's git or network configuration reaches the source.
func (s *PortsTestSuite) TestGitIsIsolatedFromTheMachine() {
	g := s.gitServer()
	commit := g.commit(map[string]string{"x.json": "1"})
	home := s.T().TempDir()
	trace := filepath.Join(home, "trace")
	s.Require().NoError(os.WriteFile(filepath.Join(home, ".gitconfig"), []byte(
		"[url \"http://bogus.invalid/\"]\n\tinsteadOf = http://127.0.0.1\n[http]\n\textraHeader = X-Leak: gitconfig\n"), 0o600))
	s.Require().NoError(os.WriteFile(filepath.Join(home, ".netrc"), []byte("machine 127.0.0.1 login bot password netrc\n"), 0o600))
	for name, value := range map[string]string{
		"HOME": home, "XDG_CONFIG_HOME": home,
		"GIT_CONFIG_COUNT": "1", "GIT_CONFIG_KEY_0": "http.extraHeader", "GIT_CONFIG_VALUE_0": "X-Leak: env",
		"GIT_CONFIG_PARAMETERS": "'http.extraHeader=X-Leak: parameters'",
		"GIT_SSL_NO_VERIFY":     "1", "GIT_TRACE_CURL": trace, "GIT_TRACE": trace,
		"GIT_DIR": filepath.Join(home, "elsewhere"),
	} {
		s.T().Setenv(name, value)
	}
	src := s.gitSource(g.URL, "main", "x.json", nil, 20*time.Second, nil)
	s.gets(src, 1, commit)
	for _, r := range g.requests() {
		s.Empty(r.header.Values("X-Leak"))
		s.Empty(r.header.Values("Authorization"))
	}
	s.NoFileExists(trace)
	s.NoDirExists(filepath.Join(home, "elsewhere"))
	for _, v := range src.env {
		s.False(strings.HasPrefix(v, "HOME=") || strings.HasPrefix(v, "GIT_"), v)
	}

	// Nor the password of the .netrc, when the source asks for one.
	g.setFront(demand("Basic " + base64.StdEncoding.EncodeToString([]byte("bot:netrc"))))
	_, err := s.gitLoad(s.gitSource(g.URL, "main", "x.json", nil, 20*time.Second, nil))
	s.EqualError(err, "the source asks for credentials, or does not accept those of the port")
	for _, r := range g.requests() {
		s.Empty(r.header.Values("Authorization"))
	}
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
	s.ErrorContains(err, "[port.g]: a git port needs the git command: ")
}
