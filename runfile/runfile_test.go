// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package runfile

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/sentrie-sh/sentrie/capabilities"
	"github.com/stretchr/testify/suite"
)

type RunfileTestSuite struct {
	suite.Suite
}

func TestRunfileTestSuite(t *testing.T) {
	suite.Run(t, new(RunfileTestSuite))
}

func (s *RunfileTestSuite) TestParseReadsEveryKey() {
	r, err := Parse([]byte(`
[capabilities]
builtins = ["now", "glob_match"]
modules = ["@sentrie/hash"]
local_modules = true
env = ["TENANT"]
deterministic_js = true
`))
	s.Require().NoError(err)
	s.Equal(&capabilities.Capabilities{
		Builtins: []string{"now", "glob_match"}, Modules: []string{"@sentrie/hash"},
		LocalModules: true, Env: []string{"TENANT"}, Deterministic: true,
	}, r.Capabilities)
}

func (s *RunfileTestSuite) TestWhatIsLeftOutIsNotGranted() {
	for _, src := range []string{"", "# a comment\n", "[capabilities]\n"} {
		r, err := Parse([]byte(src))
		s.Require().NoError(err, src)
		s.Equal(&capabilities.Capabilities{}, r.Capabilities, src)
	}
}

func (s *RunfileTestSuite) TestParseErrors() {
	for _, c := range []struct{ name, src, want string }{
		{"syntax", "[capabilities]\nbuiltins = [", "2:"},
		{"type", "[capabilities]\nbuiltins = \"now\"", "2:"},
		{"date for a list", "[capabilities]\nenv = 2026-01-01", "wrong type"},
		{"section is not a table", "capabilities = true", "1:"},
		{"section is a list of tables", "[[capabilities]]\nbuiltins = []", ""},
		{"unknown table", "[serve]\nlisten = 1", `unknown table "serve"; allowed: bind, capabilities, port`},
		{"table in another case", "[Capabilities]\nbuiltins = [\"now\"]", `unknown table "Capabilities"`},
		{"unknown key", "[capabilities]\nbuiltin = []", `[capabilities]: unknown key "builtin"; allowed: builtins, `},
		{"key in another case", "[capabilities]\nBuiltins = [\"now\"]", `unknown key "Builtins"`},
		{"same key in two cases", "[capabilities]\nbuiltins = []\nBUILTINS = [\"now\"]", `unknown key "BUILTINS"`},
		{"key given twice", "[capabilities]\nbuiltins = []\nbuiltins = [\"now\"]", "already"},
		{"grant everything", "[capabilities]\nUnrestricted = true", `unknown key "Unrestricted"`},
		{"grant everything, by tag", "[capabilities]\n- = true", `unknown key "-"`},
		{"empty name", "[capabilities]\nenv = [\"\"]", "[capabilities]: env: empty name"},
		{"short module name", "[capabilities]\nmodules = [\"hash\"]", `[capabilities]: modules: "hash" must be`},
	} {
		s.Run(c.name, func() {
			r, err := Parse([]byte(c.src))
			s.Require().Error(err)
			s.Contains(err.Error(), c.want)
			s.Nil(r)
		})
	}
}

func (s *RunfileTestSuite) TestLoadNamesTheFile() {
	path := filepath.Join(s.T().TempDir(), "sentrie.run.toml")
	_, err := Load(path)
	s.Require().ErrorIs(err, fs.ErrNotExist)
	s.Contains(err.Error(), path)

	s.Require().NoError(os.WriteFile(path, []byte("[serve]"), 0o600))
	_, err = Load(path)
	s.Require().ErrorContains(err, path)

	s.Require().NoError(os.WriteFile(path, []byte("[capabilities]\nbuiltins = [\"now\"]"), 0o600))
	r, err := Load(path)
	s.Require().NoError(err)
	s.True(r.Capabilities.AllowsBuiltin("now"))
}
