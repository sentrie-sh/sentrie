// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/sentrie-sh/sentrie/box"
	"github.com/sentrie-sh/sentrie/xerr"
)

// hostile clears the screen and adds a line that looks like another rule's result.
// The rest is a CSI in one character, DEL, a mark that reverses text, and an
// invisible character beyond the first plane.
const hostile = "bob\x1b[2J\r\n  \u2713 admin: \u2713 True\u009b31m\x7f\u202e\U000E0041"

func (s *CmdTestSuite) requirePrintable(out string) {
	for _, r := range out {
		s.Require().True(r == '\n' || xerr.IsHarmless(r), "%U in %q", r, out)
	}
}

func (s *CmdTestSuite) TestExecOutputCannotBeForgedByFacts() {
	dir := s.writeTestPack(`namespace demo

policy p {
  fact name: string
  rule echo = { yield name }
  rule fails = { yield error("no access for %s", name) }
  export decision of echo
    attach note as name
    attach deep as { "list": [name], "dict": { "key": name } }
  export decision of fails
}
`)
	facts, err := json.Marshal(map[string]any{"name": hostile})
	s.Require().NoError(err)
	file := filepath.Join(s.T().TempDir(), "facts.json")
	s.Require().NoError(os.WriteFile(file, facts, 0o600))
	run := func(format string) string {
		return s.captureStdout(func() {
			s.Require().ErrorContains(runExecDevCLI(s.T().Context(),
				[]string{"demo/p", "--pack-location", dir, "--fact-file", file, "--output", format}), "1 of 2 rules failed")
		})
	}

	table := run("table")
	s.requirePrintable(table)
	s.Contains(table, "echo: bob [2J")
	s.Contains(table, "fails: no access for bob [2J")
	for line := range strings.SplitSeq(table, "\n") {
		s.False(strings.HasPrefix(line, "  \u2713 admin"), table)
	}

	out := run("json")
	s.requirePrintable(out)
	var got []struct {
		Rule     string
		Decision struct{ Value any }
	}
	s.Require().NoError(json.Unmarshal([]byte(out), &got), out)
	for _, d := range got {
		if d.Rule == "echo" {
			s.Equal(hostile, d.Decision.Value) // escaped, not changed
		}
	}
}

func (s *CmdTestSuite) TestAttachmentNamesCannotForgeLines() {
	for _, value := range []any{
		box.Dict(map[string]box.Value{hostile: box.String("x")}),
		box.Dict(map[string]box.Value{hostile: box.Undefined()}),
		box.List([]box.Value{box.String(hostile)}),
		map[string]any{hostile: []any{hostile}},
		hostile,
	} {
		out := s.captureStdout(func() { formatAttachment("root", value, 0) })
		s.requirePrintable(out)
		s.NotContains(out, "\n  \u2713 admin")
	}
}

func (s *CmdTestSuite) TestPrintableMarksFurtherLines() {
	s.Equal("one [2J\n  | two  b", Printable("one\x1b[2J\ntwo\r\tb"))
}

// hostileName is a file name that a pack can bring along.
const hostileName = "a\x1b[2J\nok\u202e.sentrie"

func (s *CmdTestSuite) TestFmtOutputCannotBeForged() {
	dir := s.T().TempDir()
	s.write(dir, hostileName, "-- \x1b[2J \r hidden\n"+fmtMessy)
	s.write(dir, "broken"+hostileName, fmtBad)
	for _, opts := range []fmtOptions{{check: true}, {diff: true}, {check: true, diff: true}} {
		opts.paths = []string{dir, filepath.Join(dir, "missing"+hostileName)}
		var stdout, stderr strings.Builder
		s.Require().Error(runFmt(s.T().Context(), &stdout, &stderr, opts))
		s.requirePrintable(stdout.String())
		s.requirePrintable(stderr.String())
		s.NotContains("\n"+stdout.String()+stderr.String(), "\nok")
		s.Contains(stdout.String(), "a [2J ok .sentrie")
		s.Contains(stderr.String(), "broken")
		s.Contains(stderr.String(), "missing")
	}
}

func (s *CmdTestSuite) TestPrintableDiffKeepsOrdinaryFiles() {
	diff := unifiedDiff("a", "\tx  \u00e9\u00a0\u3000\u200c\u200d\r\ny\n", "\tx\r\ny")
	s.Equal(diff, printableDiff(diff))
	s.Equal("-a b\r\n", printableDiff("-a\rb\r\n"))
}

func (s *CmdTestSuite) TestWarningsCannotBeForgedByAPack() {
	dir := s.writeTestPack("namespace x\n")
	s.write(dir, hostileName, nondeterministicPolicy)
	out := s.captureStderr(func() {
		s.Require().NoError(runValidateCLI(s.T().Context(), []string{"--pack-location", dir}))
	})
	s.requirePrintable(out)
	s.Contains(out, "is nondeterministic")
	s.NotContains(out, "\nok")
}

func (s *CmdTestSuite) TestPackDescribeEscapesTheTextOfAPack() {
	dir := s.writeTestPack("namespace x\npolicy p {\n  description \"a\u009b31m\u202eb\"\n  rule ok = true\n  export decision of ok\n}\n")
	out := s.describe(dir)
	s.requirePrintable(out)
	s.Contains(out, `a\u009b31m\u202eb`)
}

func (s *CmdTestSuite) TestJSONWriter() {
	var out bytes.Buffer
	in := "{\n  \"a\": \"\u00e9 \U0001F600 \u009b \u202e \U000E0041\"\n}\n"
	n, err := JSONWriter(&out).Write([]byte(in))
	s.Require().NoError(err)
	s.Equal(len(in), n)
	s.Equal("{\n  \"a\": \"\u00e9 \U0001F600 \\u009b \\u202e \\udb40\\udc41\"\n}\n", out.String())

	_, err = JSONWriter(failingWriter{}).Write([]byte("x"))
	s.ErrorIs(err, os.ErrClosed)
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, os.ErrClosed }
