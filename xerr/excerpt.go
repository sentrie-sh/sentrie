// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package xerr

import (
	"strings"
	"unicode"
)

// Excerpt makes text from outside, such as a dataset or the answer of a server,
// fit to be part of an error. It cuts what is over limit bytes and puts a space in
// place of whatever cannot be printed, which could change the terminal or fake
// lines in it.
func Excerpt(text string, limit int) string {
	if len(text) > limit {
		text = strings.ToValidUTF8(text[:limit], "") + "... (cut)"
	}
	return strings.Map(func(r rune) rune {
		if IsHarmless(r) {
			return r
		}
		return ' '
	}, text)
}

// IsHarmless says whether a character can be shown without changing the terminal or
// the text around it. Besides what unicode.IsPrint accepts these are other spaces, and
// the two joiners that Persian, Indic scripts and emoji need.
func IsHarmless(r rune) bool {
	return unicode.IsPrint(r) || unicode.Is(unicode.Zs, r) || r == '\u200c' || r == '\u200d'
}
