// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// writeDataPackDir writes a pack with the given files (relative path to content).
func (s *CmdTestSuite) writeDataPackDir(files map[string]string) string {
	dir := s.T().TempDir()
	s.Require().NoError(os.WriteFile(filepath.Join(dir, "sentrie.pack.toml"), []byte(testPackToml), 0o600))
	for name, content := range files {
		path := filepath.Join(dir, name)
		s.Require().NoError(os.MkdirAll(filepath.Dir(path), 0o755))
		s.Require().NoError(os.WriteFile(path, []byte(content), 0o600))
	}
	return dir
}

const cmdRolesJSON = `{"admin": ["read", "write"], "viewer": ["read"]}`

// execDecision runs `sentrie exec <rule> --output json` and returns the decision
// value of the single output.
func (s *CmdTestSuite) execDecision(dir, rule, facts string) any {
	s.T().Helper()
	var runErr error
	out := s.captureStdout(func() {
		runErr = runExecDevCLI(s.T().Context(), []string{rule, "--pack-location", dir, "--output", "json", "--facts", facts})
	})
	s.Require().NoError(runErr)
	var parsed []struct {
		Decision struct {
			Value any `json:"Value"`
		} `json:"Decision"`
	}
	s.Require().NoError(json.Unmarshal([]byte(out), &parsed), out)
	s.Require().Len(parsed, 1, out)
	return parsed[0].Decision.Value
}

func (s *CmdTestSuite) TestExecCmdReadsData() {
	dir := s.writeDataPackDir(map[string]string{
		"data/roles.json":  cmdRolesJSON,
		"data/limits.json": `{"max": {"rows": 10}}`,
		"policy.sentrie": `namespace com/ex

shape Roles dict[list[string]]

data roles: Roles default "data/roles.json"
data limits default "data/limits.json"

policy typed {
  fact user: string
  let table = data roles

  rule canWrite = "write" in table[user]
  rule maxRows = data limits.max.rows
  rule readerCount = count(data roles["viewer"])
  export decision of canWrite
  export decision of maxRows
  export decision of readerCount
}
`,
	})

	s.Equal(true, s.execDecision(dir, "com/ex/typed/canWrite", `{"user":"admin"}`))
	s.Equal(false, s.execDecision(dir, "com/ex/typed/canWrite", `{"user":"viewer"}`))
	s.Equal(float64(10), s.execDecision(dir, "com/ex/typed/maxRows", `{"user":"x"}`))
	s.Equal(float64(1), s.execDecision(dir, "com/ex/typed/readerCount", `{"user":"x"}`))
}

func (s *CmdTestSuite) TestExecCmdDataListMembership() {
	dir := s.writeDataPackDir(map[string]string{
		"allow.json": `["10.0.0.1", "10.0.0.2"]`,
		"policy.sentrie": `namespace com/ex
data allowlist default "allow.json"
policy ips {
  fact ip: string
  rule allowed = ip in data allowlist
  export decision of allowed
}
`,
	})
	s.Equal(true, s.execDecision(dir, "com/ex/ips/allowed", `{"ip":"10.0.0.2"}`))
	s.Equal(false, s.execDecision(dir, "com/ex/ips/allowed", `{"ip":"8.8.8.8"}`))
}

// `data` is a contextual word: it must still work as a fact name, a field name
// and a declaration name next to reads.
func (s *CmdTestSuite) TestExecCmdDataStaysUsableAsIdentifier() {
	dir := s.writeDataPackDir(map[string]string{
		"cfg.json": `{"limit": 5}`,
		"policy.sentrie": `namespace com/ex
data data default "cfg.json"
policy ids {
  fact data: document
  rule fieldRead = data.data
  rule bothSources = data.n + data data.limit
  export decision of fieldRead
  export decision of bothSources
}
`,
	})
	s.Equal("inner", s.execDecision(dir, "com/ex/ids/fieldRead", `{"data":{"data":"inner","n":2}}`))
	s.Equal(float64(7), s.execDecision(dir, "com/ex/ids/bothSources", `{"data":{"data":"inner","n":2}}`))
}

func (s *CmdTestSuite) TestValidateCmdData() {
	policy := func(decl string) string {
		return "namespace com/ex\n" + decl + "\npolicy pol {\n  rule ok = count(data roles) > 0\n  export decision of ok\n}\n"
	}
	at := func(file string) string { return `data roles default "` + file + `"` }
	cases := []struct {
		name    string
		source  string
		files   map[string]string
		wantErr string // empty means validation succeeds
	}{
		{name: "untyped data validates", source: policy(at("roles.json")), files: map[string]string{"roles.json": cmdRolesJSON}},
		{name: "typed data validates", source: policy(`data roles: dict[list[string]] default "roles.json"`), files: map[string]string{"roles.json": cmdRolesJSON}},
		{name: "a declaration without default validates", source: policy("data roles")},
		{name: "type mismatch fails before any request", source: policy(`data roles: list[string] default "roles.json"`), files: map[string]string{"roles.json": cmdRolesJSON},
			wantErr: `default "roles.json" of data 'com/ex/roles' does not match its declared type`},
		{name: "read of an undeclared name", source: policy("data other"), wantErr: "data 'roles' not found"},
		{name: "policy-level declaration", source: "namespace com/ex\npolicy pol {\n  data roles\n  rule ok = true\n  export decision of ok\n}\n",
			wantErr: "data is declared in a namespace, not in a policy"},
		{name: "missing file", source: policy(at("nope.json")), wantErr: `default "nope.json" of data 'roles'`},
		{name: "absolute path", source: policy(at("/etc/hosts")), wantErr: "relative to the pack root"},
		{name: "parent escape", source: policy(at("../roles.json")), wantErr: "escapes the pack root"},
		{name: "directory instead of file", source: policy(at("data")), files: map[string]string{"data/x.json": "{}"}, wantErr: "not a regular file"},
		{name: "malformed JSON", source: policy(at("roles.json")), files: map[string]string{"roles.json": `{"a": [`}, wantErr: "invalid JSON"},
		{name: "trailing content", source: policy(at("roles.json")), files: map[string]string{"roles.json": `{"a": 1} 2`}, wantErr: "unexpected content"},
	}
	for _, tc := range cases {
		s.Run(tc.name, func() {
			files := map[string]string{"policy.sentrie": tc.source}
			for name, content := range tc.files {
				files[name] = content
			}
			err := runValidateCLI(s.T().Context(), []string{"--pack-location", s.writeDataPackDir(files)})
			if tc.wantErr == "" {
				s.Require().NoError(err)
				return
			}
			s.Require().Error(err)
			s.Contains(err.Error(), tc.wantErr)
		})
	}
}

const cmdRolesPolicy = "namespace com/ex\ndata roles default \"roles.json\"\npolicy pol {\n  rule ok = count(data roles) > 0\n  export decision of ok\n}\n"

func (s *CmdTestSuite) TestValidateCmdDataSymlinkOutsideRootRejected() {
	outside := filepath.Join(s.T().TempDir(), "secret.json")
	s.Require().NoError(os.WriteFile(outside, []byte(`{"k": 1}`), 0o600))
	dir := s.writeDataPackDir(map[string]string{"policy.sentrie": strings.Replace(cmdRolesPolicy, "roles.json", "link.json", 1)})
	if err := os.Symlink(outside, filepath.Join(dir, "link.json")); err != nil {
		s.T().Skipf("symlinks unavailable: %v", err)
	}
	err := runValidateCLI(s.T().Context(), []string{"--pack-location", dir})
	s.Require().Error(err)
	s.Contains(err.Error(), `default "link.json" of data 'roles'`)
}

func (s *CmdTestSuite) TestValidateCmdDataOversizeRejected() {
	dir := s.writeDataPackDir(map[string]string{"policy.sentrie": cmdRolesPolicy})
	f, err := os.Create(filepath.Join(dir, "roles.json"))
	s.Require().NoError(err)
	s.Require().NoError(f.Truncate(16<<20 + 1))
	s.Require().NoError(f.Close())
	err = runValidateCLI(s.T().Context(), []string{"--pack-location", dir})
	s.Require().Error(err)
	s.Contains(err.Error(), "larger than the")
}

// A declaration is not visible under its bare name: it is read with `data`.
func (s *CmdTestSuite) TestExecCmdBareDataNameIsNotVisible() {
	dir := s.writeDataPackDir(map[string]string{
		"roles.json":     cmdRolesJSON,
		"policy.sentrie": strings.Replace(cmdRolesPolicy, "count(data roles)", "count(roles)", 1),
	})
	var runErr error
	s.captureStdout(func() {
		runErr = runExecDevCLI(s.T().Context(), []string{"com/ex/pol/ok", "--pack-location", dir, "--output", "json"})
	})
	s.Require().ErrorContains(runErr, "read it with 'data roles'")
}

// Data may also be passed into a derive as an argument.
func (s *CmdTestSuite) TestExecCmdDataPassedIntoDerive() {
	dir := s.writeDataPackDir(map[string]string{
		"roles.json": cmdRolesJSON,
		"policy.sentrie": `namespace com/ex
data roles default "roles.json"
policy pol {
  derive has = (m: document, k: string) => { yield m[k] is defined }
  rule ok = has(data roles, "admin")
  export decision of ok
}
`,
	})
	s.Equal(true, s.execDecision(dir, "com/ex/pol/ok", "{}"))
}

// Nothing but a default can supply a value yet, so exec and bench refuse a
// pack with a declaration that has none, read or not. validate and pack
// describe evaluate nothing and accept it.
func (s *CmdTestSuite) TestCommandsRequireADefaultForEveryDeclaration() {
	dir := s.writeDataPackDir(map[string]string{
		"roles.json":     cmdRolesJSON,
		"policy.sentrie": cmdRolesPolicy,
		"later.sentrie":  "namespace com/later\ndata feed\ndata other: number\n",
	})
	for name, run := range map[string]func() error{
		"exec": func() error {
			return runExecDevCLI(s.T().Context(), []string{"com/ex/pol/ok", "--pack-location", dir})
		},
		"bench": func() error {
			return runBenchDevCLI(s.T().Context(), []string{"com/ex/pol/ok", "--pack-location", dir, "--benchtime", "1x"})
		},
	} {
		var err error
		s.captureStdout(func() { s.captureStderr(func() { err = run() }) })
		s.Require().Error(err, name)
		s.Contains(err.Error(), "data 'com/later/feed' at ", name)
		s.Contains(err.Error(), "data 'com/later/other' at ", name)
		s.Contains(err.Error(), "has no value: it declares no default", name)
		s.NotContains(err.Error(), "com/ex/roles", name)
	}

	s.Require().NoError(runValidateCLI(s.T().Context(), []string{"--pack-location", dir}))
	s.Contains(s.describe(dir, "--format", "json"), `"fqn": "com/later/feed"`)
}

func (s *CmdTestSuite) TestExecCmdExamplePackRoles() {
	dir := filepath.Join("..", "example_pack")
	rule := "sh/sentrie/example/roles/grants/allow"
	s.Equal(true, s.execDecision(dir, rule, `{"role":"admin","action":"write"}`))
	s.Equal(false, s.execDecision(dir, rule, `{"role":"viewer","action":"write"}`))
	s.Equal(false, s.execDecision(dir, rule, `{"role":"nobody","action":"read"}`))
}

func (s *CmdTestSuite) TestPackDescribeListsAPipedDataReadOnce() {
	dir := s.writeDataPackDir(map[string]string{
		"p.sentrie": "namespace a\ndata x\npolicy p {\n  let held = data x |> union([#], [#])\n  rule r = held\n  export decision of r\n}\n",
	})
	var doc struct{ Data []packDataDescription }
	s.Require().NoError(json.Unmarshal([]byte(s.describe(dir, "--format", "json")), &doc))
	s.Require().Len(doc.Data, 1)
	s.Len(doc.Data[0].ReadBy, 1)
}

// serve starts without the value, says so, and reports itself live but not
// ready. A rule that reads the missing data answers 503.
func (s *CmdTestSuite) TestServeStartsWithoutAValueAndReportsNotReady() {
	dir := s.writeDataPackDir(map[string]string{
		"roles.json": cmdRolesJSON,
		"policy.sentrie": "namespace com/ex\ndata roles default \"roles.json\"\ndata feed\n" +
			"policy pol {\n  rule ok = 1 not in data feed\n  export decision of ok\n}\n",
	})
	sp := s.startServePack(dir, "--dev-capabilities")

	resp, _ := s.getFromServe(sp, "/health")
	s.Equal(http.StatusOK, resp.StatusCode)
	resp, body := s.getFromServe(sp, "/health/deep")
	s.Require().Equal(http.StatusServiceUnavailable, resp.StatusCode, string(body))
	var deep struct {
		Components struct {
			Data map[string]map[string]any `json:"data"`
		} `json:"components"`
	}
	s.Require().NoError(json.Unmarshal(body, &deep), string(body))
	s.Equal("unhealthy", deep.Components.Data["com/ex/feed"]["status"])
	s.Equal("healthy", deep.Components.Data["com/ex/roles"]["status"])

	resp, err := http.Post("http://"+sp.addr+"/decision/com/ex/pol/ok", "application/json", strings.NewReader(`{"facts": {}}`))
	s.Require().NoError(err)
	s.Require().NoError(resp.Body.Close())
	s.Equal(http.StatusServiceUnavailable, resp.StatusCode)

	s.Contains(sp.logs.String(), "warning: data 'com/ex/feed' is not ready: it has no value yet")
	s.NotContains(sp.logs.String(), "warning: data 'com/ex/roles'")
}
