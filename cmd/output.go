// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"strings"
	"unicode"
	"unicode/utf16"

	"github.com/sentrie-sh/sentrie/xerr"
)

// Values, errors and descriptions can hold text that someone else chose: a caller's
// facts, a dataset, a pack. Printed as it is, it could clear the terminal, hide text
// or add lines that look like results.

// oneLine renders v on one line, with nothing that could change the terminal.
func oneLine(v any) string {
	return xerr.Excerpt(fmt.Sprint(v), math.MaxInt)
}

// Printable does the same for an error, which can have several lines. It marks those
// after the first, since a line break can also come from a value that it quotes.
func Printable(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = oneLine(line)
	}
	return strings.Join(lines, "\n  | ")
}

// printableDiff cleans the lines of a diff. It keeps tabs, and a carriage return at the
// end of a line, so that the diff of an ordinary file still applies.
func printableDiff(diff string) string {
	lines := strings.Split(diff, "\n")
	for i, line := range lines {
		text, crlf := strings.CutSuffix(line, "\r")
		cells := strings.Split(text, "\t")
		for j, cell := range cells {
			cells[j] = oneLine(cell)
		}
		lines[i] = strings.Join(cells, "\t")
		if crlf {
			lines[i] += "\r"
		}
	}
	return strings.Join(lines, "\n")
}

// JSONWriter escapes what encoding/json leaves in a string though it could change the
// terminal, such as U+009B and the marks that reverse the direction of text. Readers
// of the JSON get the same values. Each Write must hold whole characters.
func JSONWriter(w io.Writer) io.Writer { return jsonWriter{w} }

type jsonWriter struct{ w io.Writer }

func (j jsonWriter) Write(p []byte) (int, error) {
	var out bytes.Buffer
	for _, r := range string(p) {
		switch {
		case r < 0x7f || unicode.IsPrint(r): // JSON itself escapes those below 0x20
			out.WriteRune(r)
		case r > 0xffff:
			high, low := utf16.EncodeRune(r)
			fmt.Fprintf(&out, `\u%04x\u%04x`, high, low)
		default:
			fmt.Fprintf(&out, `\u%04x`, r)
		}
	}
	if _, err := j.w.Write(out.Bytes()); err != nil {
		return 0, err
	}
	return len(p), nil
}
