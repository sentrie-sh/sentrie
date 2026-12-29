// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"os"
	"path/filepath"
)

// exec reaches a rule whose path is also a namespace, and rejects a path that
// goes on after the rule (#346).
func (s *CmdTestSuite) TestExecResolvesThePathByPosition() {
	dir := s.writeTestPack("namespace a\npolicy b {\n  rule c = \"rule c\"\n  export decision of c\n}\n")
	inner := "namespace a/b/c\npolicy z {\n  rule r = \"rule r\"\n  export decision of r\n}\n"
	s.Require().NoError(os.WriteFile(filepath.Join(dir, "inner.sentrie"), []byte(inner), 0o600))

	for path, want := range map[string]string{"a/b/c": "rule c", "a/b/c/z": "rule r", "a/b/c/z/r": "rule r"} {
		s.Equal(want, s.execDecision(dir, path, "{}"), path)
	}
	err := runExecCLI(s.T().Context(), []string{"a/b/c/z/r/extra", "--pack-location", dir})
	s.ErrorContains(err, "policy: a/b/c/z/r/extra: not found")
}
