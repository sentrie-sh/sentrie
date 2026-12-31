// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
)

// An integer beyond 2^53 in data equals the same one in a fact, and no other,
// wherever the data comes from.
func (s *CmdTestSuite) TestExecCmdDataKeepsLargeIntegersExact() {
	const (
		same  = `[9007199254740993]`
		other = `[9007199254740992]`
	)
	policy := func(sameDecl, otherDecl string) string {
		return "namespace com/ex\ndata same" + sameDecl + "\ndata other" + otherDecl + `
policy pol {
  fact id: number
  rule v = [id in data same, id in data other]
  export decision of v
}
`
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, map[string]string{"/0": same, "/1": other}[r.URL.Path])
	}))
	s.T().Cleanup(server.Close)
	file := filepath.Join(s.T().TempDir(), "data.json")
	s.Require().NoError(os.WriteFile(file, []byte(`{"com/ex/same": `+same+`, "com/ex/other": `+other+`}`), 0o600))

	for name, c := range map[string]struct {
		source string
		args   []string
	}{
		"default file": {policy(` default "same.json"`, ` default "other.json"`), nil},
		"loaded":       {policy("", ""), []string{"--run", s.portsRunfile(server.URL, "", "com/ex/same", "com/ex/other")}},
		"data file":    {policy("", ""), []string{"--data-file", file}},
		"typed":        {policy(`: list[number]`, `: list[number]`), []string{"--data-file", file}},
	} {
		s.Run(name, func() {
			dir := s.writeDataPackDir(map[string]string{"p.sentrie": c.source, "same.json": same, "other.json": other})
			var err error
			out := s.captureStdout(func() {
				err = runExecCLI(s.T().Context(), append([]string{"com/ex/pol/v", "--pack-location", dir,
					"--output", "json", "--facts", `{"id": 9007199254740993}`}, c.args...))
			})
			s.Require().NoError(err)
			s.JSONEq(`[true, false]`, s.decisionValue(out))
		})
	}
}

// bench reads facts as exec does. It prints no value, so the rule fails when the
// number is not in the data.
func (s *CmdTestSuite) TestExecAndBenchReadLargeIntegerFactsExactly() {
	dir := s.writeDataPackDir(map[string]string{
		"same.json": `[9007199254740993]`,
		"p.sentrie": `namespace com/ex
data same default "same.json"
policy pol {
  fact id: number
  rule v = (id in data same) or error("miss")
  export decision of v
}
`,
	})
	const fact = `{"id": 9007199254740993}`
	factFile := s.writeJSON(fact)
	other := s.writeJSON(`{"com/ex/same": [9007199254740992]}`)
	for name, args := range map[string][]string{
		"--facts":     {"--facts", fact},
		"--fact-file": {"--fact-file", factFile},
	} {
		s.runBoth(dir, append(args, "--dev-capabilities"), func(command, _, _ string, err error) {
			s.NoError(err, "%s %s", command, name)
		})
		s.runBoth(dir, append(args, "--data-file", other, "--dev-capabilities"), func(command, _, _ string, err error) {
			s.ErrorContains(err, "miss", "%s %s", command, name)
		})
	}
	const huge = `{"id": 1e400}`
	for want, args := range map[string][]string{
		"facts: number 1e400 is out of range":     {"--facts", huge},
		"fact file: number 1e400 is out of range": {"--fact-file", s.writeJSON(huge)},
	} {
		s.runBoth(dir, append(args, "--dev-capabilities"), func(command, _, _ string, err error) {
			s.ErrorContains(err, want, command)
		})
	}
}
