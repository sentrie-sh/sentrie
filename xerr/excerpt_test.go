// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package xerr

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestExcerpt(t *testing.T) {
	for _, tc := range []struct{ text, want string }{
		{"", ""},
		{"plain \u00e9 \U0001F600", "plain \u00e9 \U0001F600"},
		{"0123456789012345", "0123456789012345"},
		{"01234567890123456", "0123456789012345... (cut)"},
		{"012345678901234\u00e9", "012345678901234... (cut)"}, // the cut falls inside a rune
		{"a\x1b[2J\r\nb\tc\u202ed", "a [2J  b c d"},
		{"a\xffb", "a\uFFFDb"},
		{"a\u00a0b\u3000c\u200cd\u200de", "a\u00a0b\u3000c\u200cd\u200de"},
		{"a\u2028b\u200fc\u2066d", "a b c d"},
	} {
		assert.Equal(t, tc.want, Excerpt(tc.text, 16), "%q", tc.text)
	}
	assert.Len(t, Excerpt(strings.Repeat("x", 1<<20), 500), 500+len("... (cut)"))
}
