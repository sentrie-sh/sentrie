// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sentrie-sh/sentrie/constants"
	"github.com/sentrie-sh/sentrie/xerr"
)

// writeRunfile writes a runfile whose [capabilities] table holds src, outside any pack.
func (s *CmdTestSuite) writeRunfile(src string) string {
	path := filepath.Join(s.T().TempDir(), "sentrie.run.toml")
	s.Require().NoError(os.WriteFile(path, []byte("[capabilities]\n"+src), 0o600))
	return path
}

func runExecCLI(ctx context.Context, args []string) error {
	cli := Setup(ctx, "test")
	return Execute(ctx, cli, append([]string{"sentrie", "exec"}, args...))
}

// runExecDevCLI and runBenchDevCLI are for tests that are not about the grant.
func runExecDevCLI(ctx context.Context, args []string) error {
	return runExecCLI(ctx, append(slices.Clone(args), "--dev-capabilities"))
}

func runBenchDevCLI(ctx context.Context, args []string) error {
	return runBenchCLI(ctx, append(slices.Clone(args), "--dev-capabilities"))
}

const grantCmdPolicy = `namespace com/ex
policy pol {
  use { sha256 } from @sentrie/hash as hash
  rule ok = { yield count([1]) > 0 }
  export decision of ok
}
`

const grantCmdGrant = `builtins = ["count"]
modules = ["@sentrie/hash"]
`

// evaluators are the commands that evaluate a pack and return, run on dir.
func (s *CmdTestSuite) evaluators(dir string) map[string]func(args ...string) error {
	quiet := func(run func(context.Context, []string) error, first ...string) func(args ...string) error {
		return func(args ...string) error {
			var err error
			s.captureStdout(func() { s.captureStderr(func() { err = run(s.T().Context(), append(first, args...)) }) })
			return err
		}
	}
	return map[string]func(args ...string) error{
		"exec":  quiet(runExecCLI, "com/ex/pol/ok", "--pack-location", dir),
		"bench": quiet(runBenchCLI, "com/ex/pol/ok", "--pack-location", dir, "--benchtime", "1x"),
	}
}

func (s *CmdTestSuite) TestEvaluatingWithoutARunfileGrantsNothing() {
	dir := s.writeTestPack(grantCmdPolicy)
	runs := s.evaluators(dir)
	runs["serve"] = func(args ...string) error {
		return runServeCLI(s.T().Context(), append([]string{"--pack-location", dir}, args...))
	}
	empty := s.writeRunfile("")
	for name, run := range runs {
		s.Run(name, func() {
			for _, args := range [][]string{nil, {"--run", empty}} {
				err := run(args...)
				s.Require().ErrorIs(err, xerr.ErrNotGranted)
				s.Contains(err.Error(), `policy.sentrie:3:`)
				s.Contains(err.Error(), `module "@sentrie/hash"`)
				s.Contains(err.Error(), `policy.sentrie:4:`)
				s.Contains(err.Error(), `builtin "count"`)
				s.Contains(err.Error(), "--run")
				s.Contains(err.Error(), "--dev-capabilities")
			}
		})
	}
}

func (s *CmdTestSuite) TestARunfileInThePackIsNotPickedUp() {
	dir := s.writeTestPack(grantCmdPolicy)
	s.Require().NoError(os.WriteFile(filepath.Join(dir, "sentrie.run.toml"), []byte("[capabilities]\n"+grantCmdGrant), 0o600))
	s.T().Chdir(dir)
	for name, run := range s.evaluators(".") {
		s.Require().ErrorIs(run(), xerr.ErrNotGranted, name)
	}
}

func (s *CmdTestSuite) TestRunFlagWinsOverTheEnvironment() {
	granting, empty := s.writeRunfile(grantCmdGrant), s.writeRunfile("")
	for name, run := range s.evaluators(s.writeTestPack(grantCmdPolicy)) {
		s.Run(name, func() {
			s.Require().NoError(run("--run", granting))
			s.T().Setenv(constants.EnvRun, granting)
			s.Require().NoError(run())
			s.Require().ErrorIs(run("--run", empty), xerr.ErrNotGranted)
			s.T().Setenv(constants.EnvRun, empty)
			s.Require().ErrorIs(run(), xerr.ErrNotGranted)
			s.Require().NoError(run("--run", granting))
		})
	}
}

func (s *CmdTestSuite) TestDevCapabilitiesGrantEverythingAndMarkTheTrace() {
	dir := s.writeTestPack(grantCmdPolicy)
	for name, run := range s.evaluators(dir) {
		s.Require().NoError(run("--dev-capabilities"), name)
		s.Require().NoError(run("--dev-capabilities", "--run", s.writeRunfile("")), name)
	}

	marked := func(args ...string) (any, string) {
		var stdout string
		stderr := s.captureStderr(func() {
			stdout = s.captureStdout(func() {
				s.Require().NoError(runExecCLI(s.T().Context(), append([]string{"com/ex/pol/ok", "--pack-location", dir, "--output", "json"}, args...)))
			})
		})
		var out []struct {
			Trace struct {
				Meta map[string]any `json:"meta"`
			} `json:"trace"`
		}
		s.Require().NoError(json.Unmarshal([]byte(stdout), &out), stdout)
		s.Require().Len(out, 1)
		return out[0].Trace.Meta["dev_capabilities"], stderr
	}
	mark, stderr := marked("--dev-capabilities")
	s.Equal(true, mark)
	s.Contains(stderr, "warning: --dev-capabilities lets the pack use everything it asks for")
	mark, stderr = marked("--run", s.writeRunfile(grantCmdGrant))
	s.Nil(mark)
	s.NotContains(stderr, "dev-capabilities")
}

func (s *CmdTestSuite) TestValidateChecksTheGrantOnlyWithARunfile() {
	dir := s.writeTestPack(grantCmdPolicy)
	validate := func(args ...string) error {
		return runValidateCLI(s.T().Context(), append([]string{"--pack-location", dir}, args...))
	}
	empty := s.writeRunfile("")
	s.Require().NoError(validate())
	s.Require().NoError(validate("--run", s.writeRunfile(grantCmdGrant)))
	s.Require().ErrorIs(validate("--run", empty), xerr.ErrNotGranted)
	s.T().Setenv(constants.EnvRun, empty)
	s.Require().ErrorIs(validate(), xerr.ErrNotGranted)
}

// Describing a pack evaluates nothing, so no runfile limits it (#339).
func (s *CmdTestSuite) TestPackDescribeNeedsNoGrant() {
	dir := s.writeTestPack(grantCmdPolicy)
	s.T().Setenv(constants.EnvRun, s.writeRunfile(""))
	s.captureStdout(func() {
		cli := Setup(s.T().Context(), "test")
		s.Require().NoError(Execute(s.T().Context(), cli, []string{"sentrie", "pack", "describe", "--pack-location", dir}))
	})
}

func (s *CmdTestSuite) TestCommandsRejectABadRunfile() {
	dir := s.writeTestPack(grantCmdPolicy)
	bad := s.writeRunfile("unknown = true")
	missing := filepath.Join(dir, "missing.toml")
	runs := s.evaluators(dir)
	runs["validate"] = func(args ...string) error {
		return runValidateCLI(s.T().Context(), append([]string{"--pack-location", dir}, args...))
	}
	runs["serve"] = func(args ...string) error {
		return runServeCLI(s.T().Context(), append([]string{"--pack-location", dir}, args...))
	}
	for name, run := range runs {
		s.Require().ErrorContains(run("--run", bad), `unknown key "unknown"`, name)
		s.Require().ErrorIs(run("--run", missing), os.ErrNotExist, name)
		if name != "validate" {
			s.Require().ErrorContains(run("--run", bad, "--dev-capabilities"), `unknown key "unknown"`, name)
		}
		s.Require().ErrorContains(run("--capabilities", bad), "'--capabilities' is not defined", name)
	}
}

func (s *CmdTestSuite) TestCommandsDocumentTheRunFlags() {
	for name, run := range map[string]func(context.Context, []string) error{
		"exec": runExecCLI, "serve": runServeCLI, "bench": runBenchCLI, "validate": runValidateCLI,
	} {
		out := s.captureStdout(func() {
			s.Require().NoError(run(s.T().Context(), []string{"--help"}))
		})
		s.Contains(out, "--run", name)
		s.Equal(name != "validate", strings.Contains(out, "--dev-capabilities"), name)
	}
}

// Pack code reads a variable only when the pack asks for it and the runfile
// grants it.
func (s *CmdTestSuite) TestEnvIsIntersectedWithThePermissions() {
	s.T().Setenv("SENTRIE_TEST_ASKED", "a")
	s.T().Setenv("SENTRIE_TEST_UNASKED", "b")
	dir := s.writePermissionsPack(`namespace com/ex
policy pol {
  use { read } from "./helper.ts" as helper
  rule ok = helper.read()
  export decision of ok
}
`, `env = ["SENTRIE_TEST_ASKED"]`)
	s.Require().NoError(os.WriteFile(filepath.Join(dir, "helper.ts"),
		[]byte("declare const env: any;\nexport const read = () => `${env.SENTRIE_TEST_ASKED}/${env.SENTRIE_TEST_UNASKED}`;"), 0o600))

	const warning = `asks for environment variable "SENTRIE_TEST_ASKED", which the runfile does not grant`
	for _, c := range []struct {
		name, want string
		args       []string
		warns      bool
	}{
		{"granted", "a/undefined", []string{"--run", s.writeRunfile("local_modules = true\nenv = [\"SENTRIE_TEST_ASKED\", \"SENTRIE_TEST_UNASKED\"]")}, false},
		{"not granted", "undefined/undefined", []string{"--run", s.writeRunfile("local_modules = true")}, true},
		{"dev", "a/undefined", []string{"--dev-capabilities"}, false},
	} {
		s.Run(c.name, func() {
			var stdout string
			stderr := s.captureStderr(func() {
				stdout = s.captureStdout(func() {
					s.Require().NoError(runExecCLI(s.T().Context(), append([]string{"com/ex/pol/ok", "--pack-location", dir, "--output", "json"}, c.args...)))
				})
			})
			s.Contains(stdout, `"`+c.want+`"`)
			s.Equal(c.warns, strings.Contains(stderr, warning), stderr)
		})
	}
}

// require() inside pack TypeScript is checked when the pack loads, not first
// on the request that reaches it.
func (s *CmdTestSuite) TestCommandsCheckTypeScriptRequiresAtLoad() {
	dir := s.writeTestPack(`namespace com/ex
policy pol {
  use { id } from "./helper.ts" as helper
  rule ok = { yield helper.id() != "" }
  export decision of ok
}
`)
	s.Require().NoError(os.WriteFile(filepath.Join(dir, "helper.ts"),
		[]byte("import { v4 } from \"@sentrie/uuid\";\nexport const id = () => v4();"), 0o600))
	run := s.writeRunfile("modules = [\"@sentrie/hash\"]\nlocal_modules = true")

	err := runValidateCLI(s.T().Context(), []string{"--pack-location", dir, "--run", run})
	s.Require().Error(err)
	s.True(errors.Is(err, xerr.ErrNotGranted))
	s.Contains(err.Error(), `require("@sentrie/uuid")`)

	err = runServeCLI(s.T().Context(), []string{"--pack-location", dir, "--run", run})
	s.Require().Error(err)
	s.True(errors.Is(err, xerr.ErrNotGranted))

	granted := s.writeRunfile("modules = [\"@sentrie/uuid\"]\nlocal_modules = true")
	s.Require().NoError(runValidateCLI(s.T().Context(), []string{"--pack-location", dir, "--run", granted}))
}
