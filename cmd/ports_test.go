// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
)

const portsCmdPolicy = `namespace com/ex
data feed: number default "n.json" max_age "1m"
data other: number
policy pol {
  rule sum = data feed + data other
  rule alive = true
  export decision of sum
  export decision of alive
}
`

func (s *CmdTestSuite) portsPack() string {
	return s.writeDataPackDir(map[string]string{"n.json": "1", "p.sentrie": portsCmdPolicy})
}

// portsRunfile writes a runfile with one port and a bind per declaration.
func (s *CmdTestSuite) portsRunfile(url, portLines string, data ...string) string {
	text := fmt.Sprintf("[port.p]\nadapter = \"https\"\nurl = %q\nrefresh = \"1h\"\n%s\n", url, portLines)
	for i, name := range data {
		text += fmt.Sprintf("[bind.b%d]\nport = \"p\"\npath = \"/%d\"\ndata = [%q]\n", i, i, name)
	}
	path := filepath.Join(s.T().TempDir(), "sentrie.run.toml")
	s.Require().NoError(os.WriteFile(path, []byte(text), 0o600))
	return path
}

// portsOrigin answers /0 with 10 and /1 with 20.
func (s *CmdTestSuite) portsOrigin(hits *atomic.Int32) string {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits != nil {
			hits.Add(1)
		}
		_, _ = io.WriteString(w, map[string]string{"/0": "10", "/1": "20"}[r.URL.Path])
	}))
	s.T().Cleanup(server.Close)
	return server.URL
}

func (s *CmdTestSuite) TestExecAndBenchUseTheLoadedData() {
	dir := s.portsPack()
	run := s.portsRunfile(s.portsOrigin(nil), "", "com/ex/feed", "com/ex/other")
	var runErr error
	out := s.captureStdout(func() {
		s.captureStderr(func() {
			runErr = runExecCLI(s.T().Context(), []string{"com/ex/pol/sum", "--pack-location", dir, "--output", "json", "--run", run})
		})
	})
	s.Require().NoError(runErr)
	s.Contains(out, `"value": 30`, "the loaded value, not the default")

	// --dev-capabilities keeps the ports of the runfile.
	var stderr string
	out = s.captureStdout(func() {
		stderr = s.captureStderr(func() {
			runErr = runBenchDevCLI(s.T().Context(), []string{"com/ex/pol/sum", "--pack-location", dir, "--run", run, "--benchtime", "1x"})
		})
	})
	s.Require().NoError(runErr, stderr)
	s.NotEmpty(benchLines(out))
	s.Contains(stderr, "warning: data 'com/ex/feed' goes stale between two loads")
}

func (s *CmdTestSuite) TestExecAndBenchFailWhenTheDataCannotBeLoaded() {
	dir := s.portsPack()
	down := httptest.NewServer(http.NotFoundHandler())
	s.T().Cleanup(down.Close)
	url := s.portsOrigin(nil)
	for name, c := range map[string]struct {
		run  string
		want []string
	}{
		// feed has a default: it must not answer for a load that failed.
		"failed load": {s.portsRunfile(down.URL, "", "com/ex/feed", "com/ex/other"),
			[]string{"loading [bind.b0]: the source answered 404", "loading [bind.b1]: the source answered 404"}},
		"undeclared name": {s.portsRunfile(url, "", "com/ex/feed", "com/ex/nope"),
			[]string{`[bind.b1]: data: the pack does not declare "com/ex/nope"`}},
		"unfed": {s.portsRunfile(url, "", "com/ex/feed"),
			[]string{"data 'com/ex/other' at ", "has no value: it declares no default, and no bind in a runfile feeds it"}},
		"no token": {s.portsRunfile(url, `auth = { bearer = { env = "SENTRIE_TEST_NO_TOKEN" } }`, "com/ex/other"),
			[]string{"environment variable SENTRIE_TEST_NO_TOKEN is not set"}},
	} {
		for command, run := range map[string]func() error{
			"exec": func() error {
				return runExecCLI(s.T().Context(), []string{"com/ex/pol/alive", "--pack-location", dir, "--run", c.run})
			},
			"bench": func() error {
				return runBenchCLI(s.T().Context(), []string{"com/ex/pol/alive", "--pack-location", dir, "--run", c.run, "--benchtime", "1x"})
			},
		} {
			var err error
			s.captureStdout(func() { s.captureStderr(func() { err = run() }) })
			for _, want := range c.want {
				s.ErrorContains(err, want, "%s %s", command, name)
			}
		}
	}
}

func (s *CmdTestSuite) TestValidateChecksBindsWithoutLoading() {
	dir := s.portsPack()
	var hits atomic.Int32
	url := s.portsOrigin(&hits)
	auth := `auth = { bearer = { env = "SENTRIE_TEST_NO_TOKEN" } }`
	validate := func(run string) (string, error) {
		var err error
		stderr := s.captureStderr(func() {
			err = runValidateCLI(s.T().Context(), []string{"--pack-location", dir, "--run", run})
		})
		return stderr, err
	}

	stderr, err := validate(s.portsRunfile(url, auth, "com/ex/feed"))
	s.Require().NoError(err, "validate needs neither a token nor a feed for every declaration")
	s.Contains(stderr, "warning: data 'com/ex/feed' goes stale")
	_, err = validate(s.portsRunfile(url, auth, "com/ex/nope"))
	s.ErrorContains(err, `the pack does not declare "com/ex/nope"`)
	s.Zero(hits.Load())
}

// serve listens at once, answers what needs no data during the first load, and
// makes a read wait for it. The token comes from the environment.
func (s *CmdTestSuite) TestServeLoadsInTheBackground() {
	release := make(chan struct{})
	var token atomic.Value
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token.Store(r.Header.Get("Authorization"))
		select {
		case <-release:
			_, _ = io.WriteString(w, "10")
		case <-r.Context().Done():
		}
	}))
	s.T().Cleanup(server.Close)
	s.T().Setenv("SENTRIE_TEST_TOKEN", "t0k3n")
	dir := s.writeDataPackDir(map[string]string{
		"p.sentrie": "namespace com/ex\ndata feed: number\ndata unfed\npolicy pol {\n  rule v = data feed\n  rule alive = true\n  export decision of v\n  export decision of alive\n}\n",
	})
	run := s.portsRunfile(server.URL, "timeout = \"1m\"\nauth = { bearer = { env = \"SENTRIE_TEST_TOKEN\" } }", "com/ex/feed")
	sp := s.startServePack(dir, "--run", run)

	decide := func(rule, timeout string) (int, string) {
		req, err := http.NewRequest(http.MethodPost, "http://"+sp.addr+"/decision/com/ex/pol/"+rule, strings.NewReader(`{"facts": {}}`))
		s.Require().NoError(err)
		if timeout != "" {
			req.Header.Set("Sentrie-Timeout", timeout)
		}
		resp, err := http.DefaultClient.Do(req)
		s.Require().NoError(err)
		defer func() { _ = resp.Body.Close() }()
		body, err := io.ReadAll(resp.Body)
		s.Require().NoError(err)
		return resp.StatusCode, string(body)
	}

	code, body := decide("alive", "")
	s.Equal(http.StatusOK, code, body)
	code, body = decide("v", "200ms")
	s.Equal(http.StatusServiceUnavailable, code, body)
	s.Contains(body, "is still being fetched", "it waited for the load")
	s.Contains(sp.logs.String(), "warning: data 'com/ex/unfed' has no default and no bind")
	s.NotContains(sp.logs.String(), "data 'com/ex/feed' has no default")

	close(release)
	// This one waits if the load has not finished yet.
	code, body = decide("v", "")
	s.Equal(http.StatusOK, code, body)
	s.Contains(body, "10")
	s.Equal("Bearer t0k3n", token.Load())
}

// With a default and a bind, serve answers from the default until a load has
// succeeded.
func (s *CmdTestSuite) TestServeAnswersFromTheDefaultUntilALoadSucceeds() {
	down := httptest.NewServer(http.NotFoundHandler())
	s.T().Cleanup(down.Close)
	sp := s.startServePack(s.portsPack(), "--run", s.portsRunfile(down.URL, "", "com/ex/feed"))
	_, body := s.getFromServe(sp, "/health/deep")
	s.Contains(string(body), `"com/ex/feed":{"status":"healthy"`)
}

func (s *CmdTestSuite) TestServeRefusesBadBindsAndAMissingToken() {
	dir := s.portsPack()
	for want, run := range map[string]string{
		`the pack does not declare "com/ex/nope"`: s.portsRunfile("https://h", "", "com/ex/nope"),
		"SENTRIE_TEST_NO_TOKEN is not set":        s.portsRunfile("https://h", `auth = { bearer = { env = "SENTRIE_TEST_NO_TOKEN" } }`, "com/ex/other"),
	} {
		var err error
		s.captureStderr(func() {
			err = Execute(s.T().Context(), Setup(s.T().Context(), "test"), []string{"sentrie", "serve", "--pack-location", dir, "--run", run})
		})
		s.ErrorContains(err, want)
	}
}
