// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
)

func (s *CmdTestSuite) writeJSON(content string) string {
	path := filepath.Join(s.T().TempDir(), "data.json")
	s.Require().NoError(os.WriteFile(path, []byte(content), 0o600))
	return path
}

// runBoth runs exec and then bench over dir with the extra arguments.
func (s *CmdTestSuite) runBoth(dir string, extra []string, check func(command, stdout, stderr string, err error)) {
	for _, command := range []string{"exec", "bench"} {
		args := append([]string{"com/ex/pol/v", "--pack-location", dir}, extra...)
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

// pathsOrigin answers every path with a number, and records the paths.
func (s *CmdTestSuite) pathsOrigin(body string) (url string, paths func() []string) {
	var mu sync.Mutex
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.URL.Path)
		mu.Unlock()
		_, _ = io.WriteString(w, body)
	}))
	s.T().Cleanup(server.Close)
	return server.URL, func() []string {
		mu.Lock()
		defer mu.Unlock()
		out := seen
		seen = nil
		return out
	}
}

const twoData = "data a: number default \"one.json\"\ndata b: number"

func (s *CmdTestSuite) succeedsWith(want string) func(command, stdout, stderr string, err error) {
	return func(command, stdout, stderr string, err error) {
		s.Require().NoError(err, "%s: %s", command, stderr)
		s.NotContains(stderr, "warning: loading", command)
		if command == "exec" {
			s.JSONEq(want, s.decisionValue(stdout))
		}
	}
}

// The file wins over a default and a bind, needs no runfile, and a bind loads
// only for what the file leaves out.
func (s *CmdTestSuite) TestDataFileSuppliesData() {
	dir := s.valuePack(twoData, "[data a, data b]")
	all := s.writeJSON(`{"com/ex/a": 30, "com/ex/b": 40}`)
	s.runBoth(dir, []string{"--data-file", all}, s.succeedsWith(`[30, 40]`))
	s.runBoth(dir, []string{"--data-file", s.writeJSON(`{"com/ex/b": 40}`)}, s.succeedsWith(`[1, 40]`))

	url, paths := s.pathsOrigin("10")
	auth := `auth = { bearer = { env = "SENTRIE_TEST_NO_TOKEN" } }`
	run := s.portsRunfile(url, auth, "com/ex/a", "com/ex/b")
	s.runBoth(dir, []string{"--run", run, "--data-file", all}, s.succeedsWith(`[30, 40]`))
	s.Empty(paths(), "nothing left to load, so no request and no token")

	// Only the bind of b still loads.
	run = s.portsRunfile(url, "", "com/ex/a", "com/ex/b")
	s.runBoth(dir, []string{"--run", run, "--data-file", s.writeJSON(`{"com/ex/a": 30}`)}, s.succeedsWith(`[30, 10]`))
	s.Equal([]string{"/1", "/1"}, paths())

	// One bind, one of its declarations in the file: the load does not
	// overwrite it.
	text := fmt.Sprintf("[port.p]\nadapter = \"https\"\nurl = %q\nrefresh = \"1h\"\n[bind.b]\nport = \"p\"\npath = \"/x\"\ndata = [\"com/ex/a\", \"com/ex/b\"]\n", url)
	run = filepath.Join(s.T().TempDir(), "sentrie.run.toml")
	s.Require().NoError(os.WriteFile(run, []byte(text), 0o600))
	s.runBoth(dir, []string{"--run", run, "--data-file", s.writeJSON(`{"com/ex/a": 30}`)}, s.succeedsWith(`[30, 10]`))
	s.Equal([]string{"/x", "/x"}, paths())
}

// A load that fails for the rest of a bind falls back as usual, and the data
// from the file is not reported as a default.
func (s *CmdTestSuite) TestDataFileWithAFailingLoad() {
	gone := httptest.NewServer(http.NotFoundHandler())
	s.T().Cleanup(gone.Close)
	dir := s.valuePack("data a: number default \"one.json\"\ndata b: number default \"two.json\"", "[data a, data b]")
	run := s.portsRunfile(gone.URL, "", "com/ex/a", "com/ex/b")
	s.runBoth(dir, []string{"--run", run, "--data-file", s.writeJSON(`{"com/ex/a": 30}`)}, func(command, stdout, stderr string, err error) {
		s.Require().NoError(err, command)
		failed, defaulted := warned(stderr)
		s.Equal([]string{"b1"}, failed, command)
		s.Equal([]string{"b"}, defaulted, command)
		if command == "exec" {
			s.JSONEq(`[30, 2]`, s.decisionValue(stdout))
		}
	})
}

func (s *CmdTestSuite) TestDataFileErrors() {
	dir := s.valuePack(twoData, "[data a, data b]")
	for name, c := range map[string]struct {
		content string
		want    []string
	}{
		"data that nothing gives": {`{"com/ex/a": 1}`, []string{"data 'com/ex/b' at ", "has no value"}},
		"empty object":            {`{}`, []string{"data 'com/ex/b' at "}},
		"undeclared names": {`{"com/ex/b": 1, "com/ex/z": 1, "b": 2}`,
			[]string{"the pack does not declare data 'b'\n", "the pack does not declare data 'com/ex/z'"}},
		"wrong type":        {`{"com/ex/b": "x"}`, []string{"data 'com/ex/b' from bind 'data-file' does not match its declared type"}},
		"null for a type":   {`{"com/ex/b": null}`, []string{"data 'com/ex/b' from bind 'data-file' does not match its declared type"}},
		"list":              {`[1]`, []string{"must be a JSON object"}},
		"string":            {`"x"`, []string{"must be a JSON object"}},
		"null":              {`null`, []string{"must be a JSON object"}},
		"bad JSON":          {`{"com/ex/b": `, []string{"invalid JSON"}},
		"empty file":        {``, []string{"invalid JSON"}},
		"trailing content":  {`{"com/ex/b": 1} {}`, []string{"invalid JSON"}},
		"name twice":        {`{"com/ex/b": 1, "com/ex/b": 2}`, []string{"invalid JSON", "duplicate"}},
		"name twice inside": {`{"com/ex/b": {"k": 1, "k": 2}}`, []string{"invalid JSON", "duplicate"}},
		"number too large":  {`{"com/ex/b": 1e400}`, []string{"data 'com/ex/b': number 1e400 is out of range"}},
	} {
		path := s.writeJSON(c.content)
		s.runBoth(dir, []string{"--data-file", path}, func(command, stdout, _ string, err error) {
			for _, want := range c.want {
				s.ErrorContains(err, want, "%s %s", command, name)
			}
			if name != "data that nothing gives" && name != "empty object" {
				s.ErrorContains(err, "--data-file "+path+": ", "%s %s", command, name)
			}
			s.NotContains(stdout, "decision", "%s %s", command, name)
		})
	}
	missing := filepath.Join(s.T().TempDir(), "none.json")
	s.runBoth(dir, []string{"--data-file", missing}, func(command, _, _ string, err error) {
		s.ErrorIs(err, os.ErrNotExist, command)
	})
	ok := s.writeJSON(`{"com/ex/b": 1}`)
	s.runBoth(dir, []string{"--data-file="}, func(command, _, _ string, err error) {
		s.ErrorContains(err, "--data-file needs a file", command)
	})
	s.runBoth(dir, []string{"--data-file", ok, "--data-file", ok}, func(command, _, _ string, err error) {
		s.ErrorContains(err, "--data-file is given more than once", command)
	})
}

func (s *CmdTestSuite) TestDataFileIsTracedAndReachesUnexportedData() {
	dir := s.writeDataPackDir(map[string]string{
		"lib.sentrie": "namespace com/lib\ndata hidden: number\npolicy pol {\n  rule r = data hidden\n  export decision of r\n}\n",
	})
	content := `{"com/lib/hidden": 5}`
	var err error
	out := s.captureStdout(func() {
		err = runExecCLI(s.T().Context(), []string{"com/lib/pol/r", "--pack-location", dir, "--output", "json", "--data-file", s.writeJSON(content)})
	})
	s.Require().NoError(err)
	var parsed []struct {
		Trace struct {
			Meta struct {
				Data []map[string]string `json:"data"`
			} `json:"meta"`
		} `json:"trace"`
	}
	s.Require().NoError(json.Unmarshal([]byte(out), &parsed), out)
	s.Equal([]map[string]string{{
		"name": "com/lib/hidden", "bind": "data-file", "version": fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(content))),
	}}, parsed[0].Trace.Meta.Data)
}

func (s *CmdTestSuite) TestServeAndValidateHaveNoDataFile() {
	dir := s.valuePack(twoData, "[data a, data b]")
	file := s.writeJSON(`{}`)
	for _, command := range []string{"serve", "validate"} {
		ctx, cancel := context.WithCancel(s.T().Context())
		var err error
		s.captureStdout(func() {
			s.captureStderr(func() {
				err = Execute(ctx, Setup(ctx, "test"), []string{"sentrie", command, "--pack-location", dir, "--data-file", file})
			})
		})
		cancel()
		s.ErrorContains(err, "data-file", command)
	}
}

// A file value never goes stale, however long the command runs.
func (s *CmdTestSuite) TestDataFileValuesDoNotGoStale() {
	dir := s.valuePack("data a: number max_age \"1ns\"\ndata b: number", "[data a, data b]")
	s.runBoth(dir, []string{"--data-file", s.writeJSON(`{"com/ex/a": 3, "com/ex/b": 4}`)}, s.succeedsWith(`[3, 4]`))
}
