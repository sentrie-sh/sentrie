// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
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
	var stderr string
	out := s.captureStdout(func() {
		stderr = s.captureStderr(func() {
			runErr = runExecCLI(s.T().Context(), []string{"com/ex/pol/sum", "--pack-location", dir, "--output", "json", "--run", run})
		})
	})
	s.Require().NoError(runErr)
	s.NotContains(stderr, "goes stale", "exec loads once")
	s.Contains(out, `"value": 30`, "the loaded value, not the default")

	// --dev-capabilities keeps the ports of the runfile.
	out = s.captureStdout(func() {
		stderr = s.captureStderr(func() {
			runErr = runBenchDevCLI(s.T().Context(), []string{"com/ex/pol/sum", "--pack-location", dir, "--run", run, "--benchtime", "1x"})
		})
	})
	s.Require().NoError(runErr, stderr)
	s.NotEmpty(benchLines(out))
	s.NotContains(stderr, "goes stale", "exec and bench load once")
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
	// serve keeps loading, so it says when that is too seldom.
	s.Contains(sp.logs.String(), "warning: data 'com/ex/feed' goes stale between two loads")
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

// runLoading runs exec and then bench over a pack with the runfile, and hands
// each one's output to check.
func (s *CmdTestSuite) runLoading(dir, run string, check func(command, stdout, stderr string, err error)) {
	for _, command := range []string{"exec", "bench"} {
		args := []string{"com/ex/pol/v", "--pack-location", dir, "--run", run}
		var err error
		var stdout, stderr string
		stdout = s.captureStdout(func() {
			stderr = s.captureStderr(func() {
				if command == "exec" {
					err = runExecCLI(s.T().Context(), append(args, "--output", "json"))
				} else {
					err = runBenchCLI(s.T().Context(), append(args, "--benchtime", "1x"))
				}
			})
		})
		check(command, stdout, stderr, err)
	}
}

// valuePack declares the given data and answers with all of them in a list.
func (s *CmdTestSuite) valuePack(decls, list string) string {
	return s.writeDataPackDir(map[string]string{
		"one.json":  "1",
		"two.json":  "2",
		"p.sentrie": "namespace com/ex\n" + decls + "\npolicy pol {\n  rule v = " + list + "\n  export decision of v\n}\n",
	})
}

// answers serves the status and body of each path.
func (s *CmdTestSuite) answers(byPath map[string]struct {
	status int
	body   string
}) string {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a := byPath[r.URL.Path]
		w.WriteHeader(a.status)
		_, _ = io.WriteString(w, a.body)
	}))
	s.T().Cleanup(server.Close)
	return server.URL
}

type answer = struct {
	status int
	body   string
}

const fellBack = "has its default value"

// warned returns the lines of stderr that report a failed load, and the names
// of the data reported as having its default value.
func warned(stderr string) (failed, defaulted []string) {
	for line := range strings.Lines(stderr) {
		line = strings.TrimSuffix(line, "\n")
		if rest, ok := strings.CutPrefix(line, "warning: loading [bind."); ok {
			bind, _, _ := strings.Cut(rest, "]")
			failed = append(failed, bind)
		}
		if name, ok := strings.CutSuffix(line, "' "+fellBack); ok {
			defaulted = append(defaulted, strings.TrimPrefix(name, "warning: data 'com/ex/"))
		}
	}
	return failed, defaulted
}

// A default is the fallback of data that has a bind: exec and bench go on with
// it, and say so, when the load fails.
func (s *CmdTestSuite) TestExecAndBenchFallBackToDefaults() {
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	for name, url := range map[string]string{
		"source down": gone.URL,
		"500":         s.answers(map[string]answer{"/0": {500, ""}}),
		"wrong type":  s.answers(map[string]answer{"/0": {200, `"ten"`}}),
	} {
		run := s.portsRunfile(url, "", "com/ex/a")
		s.Run(name, func() {
			s.runLoading(s.valuePack(`data a: number default "one.json"`, "[data a]"), run, func(command, stdout, stderr string, err error) {
				s.Require().NoError(err, command)
				failed, defaulted := warned(stderr)
				s.Equal([]string{"b0"}, failed, command)
				s.Equal([]string{"a"}, defaulted, command)
				if command == "exec" {
					s.JSONEq(`[1]`, s.decisionValue(stdout))
				}
			})
			s.runLoading(s.valuePack(`data a: number`, "[data a]"), run, func(command, stdout, stderr string, err error) {
				s.ErrorContains(err, "loading [bind.b0]: ", command)
				s.ErrorContains(err, "data 'com/ex/a' cannot be read: it has no value yet", command)
				s.NotContains(stderr, "warning: loading", command)
				s.NotContains(stderr, fellBack, command)
				s.NotContains(stdout, "decision", command)
			})
		})
	}
}

func (s *CmdTestSuite) TestExecAndBenchFallBackPerDeclaration() {
	url := s.answers(map[string]answer{"/0": {200, "10"}, "/1": {500, ""}, "/2": {500, ""}, "/3": {200, `"x"`}})
	runfile := func(binds map[string]string) string {
		text := fmt.Sprintf("[port.p]\nadapter = \"https\"\nurl = %q\nrefresh = \"1h\"\n", url)
		for path, data := range binds {
			text += fmt.Sprintf("[bind.b%s]\nport = \"p\"\npath = \"/%s\"\ndata = [%s]\n", path, path, data)
		}
		file := filepath.Join(s.T().TempDir(), "sentrie.run.toml")
		s.Require().NoError(os.WriteFile(file, []byte(text), 0o600))
		return file
	}
	// unbound has a default and no bind, so it is never reported.
	const both = "data a: number default \"one.json\"\ndata b: number default \"two.json\"\ndata unbound default \"one.json\""
	for name, c := range map[string]struct {
		decls     string
		binds     map[string]string
		want      string   // exec's value; "" when the command fails
		failed    []string // the binds that fail
		defaulted []string // reported as having the default
		unready   []string // reported as unreadable
	}{
		"a source that works wins over the default": {
			decls: both, binds: map[string]string{"0": `"com/ex/a", "com/ex/b"`}, want: `[10, 10]`,
		},
		"one bind fails and one loads": {
			decls: both, binds: map[string]string{"0": `"com/ex/a"`, "1": `"com/ex/b"`}, want: `[10, 2]`,
			failed: []string{"b1"}, defaulted: []string{"b"},
		},
		"both fail": {
			decls: both, binds: map[string]string{"1": `"com/ex/a"`, "2": `"com/ex/b"`}, want: `[1, 2]`,
			failed: []string{"b1", "b2"}, defaulted: []string{"a", "b"},
		},
		"both fail and one has no default": {
			decls:  "data a: number default \"one.json\"\ndata b: number",
			binds:  map[string]string{"1": `"com/ex/a"`, "2": `"com/ex/b"`},
			failed: []string{"b1", "b2"}, unready: []string{"b"},
		},
		"both fail and neither has a default": {
			decls:  "data a: number\ndata b: number",
			binds:  map[string]string{"1": `"com/ex/a"`, "2": `"com/ex/b"`},
			failed: []string{"b1", "b2"}, unready: []string{"a", "b"},
		},
		"one declaration of a dataset rejects it and has a default": {
			decls: "data a: number default \"one.json\"\ndata b default \"two.json\"",
			binds: map[string]string{"3": `"com/ex/a", "com/ex/b"`}, want: `[1, "x"]`,
			failed: []string{"b3"}, defaulted: []string{"a"},
		},
		"one declaration of a dataset rejects it and has none": {
			decls:  "data a: number\ndata b default \"two.json\"",
			binds:  map[string]string{"3": `"com/ex/a", "com/ex/b"`},
			failed: []string{"b3"}, unready: []string{"a"},
		},
	} {
		s.Run(name, func() {
			s.runLoading(s.valuePack(c.decls, "[data a, data b]"), runfile(c.binds), func(command, stdout, stderr string, err error) {
				failed, defaulted := warned(stderr)
				if c.want == "" {
					s.Require().Error(err, command)
					s.Empty(failed, command)
					s.Empty(defaulted, command)
					for _, bind := range c.failed {
						s.ErrorContains(err, "loading [bind."+bind+"]: ", command)
					}
					for _, data := range []string{"a", "b"} {
						line := "data 'com/ex/" + data + "' cannot be read: it has no value yet"
						if slices.Contains(c.unready, data) {
							s.ErrorContains(err, line, command)
						} else {
							s.NotContains(err.Error(), line, command)
						}
					}
					return
				}
				s.Require().NoError(err, command)
				if command == "exec" {
					s.JSONEq(c.want, s.decisionValue(stdout))
				}
				s.Equal(c.failed, failed, command)
				s.Equal(c.defaulted, defaulted, command)
				s.NotContains(stderr, "unbound", command)
			})
		})
	}
}

// decisionValue is the value of exec's single output, as JSON.
func (s *CmdTestSuite) decisionValue(stdout string) string {
	var parsed []struct {
		Decision struct {
			Value json.RawMessage `json:"value"`
		} `json:"decision"`
	}
	s.Require().NoError(json.Unmarshal([]byte(stdout), &parsed), stdout)
	s.Require().Len(parsed, 1, stdout)
	return string(parsed[0].Decision.Value)
}

// A command that is stopped during a load does not go on with the defaults.
func (s *CmdTestSuite) TestExecAndBenchStoppedDuringALoadDoNotFallBack() {
	dir := s.valuePack(`data a: number default "one.json"`, "[data a]")
	for _, command := range []string{"exec", "bench"} {
		ctx, cancel := context.WithCancel(s.T().Context())
		server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			cancel()
			<-r.Context().Done()
		}))
		run := s.portsRunfile(server.URL, "", "com/ex/a")
		var err error
		var stderr string
		s.captureStdout(func() {
			stderr = s.captureStderr(func() {
				cli := Setup(ctx, "test")
				err = Execute(ctx, cli, []string{"sentrie", command, "com/ex/pol/v", "--pack-location", dir, "--run", run})
			})
		})
		s.ErrorContains(err, "loading [bind.b0]: ", command)
		s.NotContains(stderr, fellBack, command)
		cancel()
		server.Close()
	}
}

// serve waits for the loads that it cancels, so that a shutdown leaves nothing
// of a git load on disk.
func (s *CmdTestSuite) TestServeCleansUpAHangingGitLoad() {
	if _, err := exec.LookPath("git"); err != nil {
		s.T().Skip("no git command")
	}
	s.signalTestBinary() // built before TMPDIR changes, which its directory would follow
	dir := s.T().TempDir()
	s.T().Setenv("TMPDIR", dir)
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	s.T().Cleanup(func() {
		server.CloseClientConnections()
		server.Close()
	})
	run := filepath.Join(s.T().TempDir(), "sentrie.run.toml")
	s.Require().NoError(os.WriteFile(run, fmt.Appendf(nil, "[port.g]\nadapter = \"git\"\nurl = %q\nref = \"main\"\nrefresh = \"1h\"\n"+
		"[bind.b]\nport = \"g\"\npath = \"x.json\"\ndata = [\"com/ex/feed\"]\n", server.URL), 0o600))
	sp := s.startServePack(s.portsPack(), "--run", run)
	left := func() []string {
		found, err := filepath.Glob(filepath.Join(dir, "sentrie-git-*"))
		s.Require().NoError(err)
		return found
	}
	s.Require().Eventually(func() bool { return len(left()) == 1 }, 10*time.Second, 10*time.Millisecond)

	s.Require().NoError(sp.cmd.Process.Signal(syscall.SIGTERM))
	select {
	case <-sp.exited:
	case <-time.After(20 * time.Second):
		s.FailNow("serve did not stop", sp.logs.String())
	}
	s.Require().NoError(sp.err, sp.logs.String())
	s.Empty(left())
}

// The same on the way out of a serve that cannot listen, where only serve
// itself cancels the loads.
func (s *CmdTestSuite) TestServeThatCannotListenCleansUpAHangingGitLoad() {
	if _, err := exec.LookPath("git"); err != nil {
		s.T().Skip("no git command")
	}
	dir := s.T().TempDir()
	s.T().Setenv("TMPDIR", dir)
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	s.T().Cleanup(func() {
		server.CloseClientConnections()
		server.Close()
	})
	run := filepath.Join(s.T().TempDir(), "sentrie.run.toml")
	s.Require().NoError(os.WriteFile(run, fmt.Appendf(nil, "[port.g]\nadapter = \"git\"\nurl = %q\nref = \"main\"\nrefresh = \"1h\"\n"+
		"[bind.b]\nport = \"g\"\npath = \"x.json\"\ndata = [\"com/ex/feed\"]\n", server.URL), 0o600))
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = taken.Close() })
	_, port, err := net.SplitHostPort(taken.Addr().String())
	s.Require().NoError(err)

	pack := s.portsPack()
	s.captureStderr(func() {
		err = runServeCLI(s.T().Context(), []string{"--pack-location", pack, "--run", run, "--http-listen", "127.0.0.1", "--http-port", port})
	})
	s.Require().ErrorContains(err, "--http-port")
	left, err := filepath.Glob(filepath.Join(dir, "sentrie-git-*"))
	s.Require().NoError(err)
	s.Empty(left)
}
