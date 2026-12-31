// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/sentrie-sh/sentrie/box"
)

// hostile clears the screen and adds a line that looks like another rule's result.
// The rest is a CSI in one character, DEL, a mark that reverses text, and an
// invisible character beyond the first plane.
const hostile = "bob\x1b[2J\r\n  \u2713 admin: \u2713 True\u009b31m\x7f\u202e\U000E0041"

func (s *CmdTestSuite) requirePrintable(out string) {
	for _, r := range out {
		s.Require().True(r == '\n' || unicode.IsPrint(r), "%U in %q", r, out)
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

func (s *CmdTestSuite) TestPrintableKeepsLineBreaks() {
	s.Equal("one [2J\ntwo  b", Printable("one\x1b[2J\ntwo\r\tb"))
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
