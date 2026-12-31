// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package format

func (s *FormatTestSuite) TestDataDeclarations() {
	s.assertFormats(`namespace a
data   bare
data typed:dict[list[string]]
data all : number @max(3)   default   "d/x.json"    max_age   "30m"
data fallback default "f.json"
data aged max_age "1h"
export   data   typed
`, `namespace a

data bare

data typed: dict[list[string]]

data all: number @max(3) default "d/x.json" max_age "30m"

data fallback default "f.json"

data aged max_age "1h"

export data typed
`)
}

// A `/` after `data <name>` would extend the name, so a division keeps the
// parentheses around a left side that ends in a read. Source checks that the
// output parses to the input program.
func (s *FormatTestSuite) TestDataReadBeforeDivision() {
	for in, want := range map[string]string{
		"data x":             "data x",
		"data acme/b/x":      "data acme/b/x",
		"(data x) / n":       "(data x) / n",
		"(data a/b) / n":     "(data a/b) / n",
		"(a * data x) / n":   "(a * data x) / n",
		"(-data x) / n":      "(-data x) / n",
		"(a + data x) / n":   "(a + data x) / n",
		"(data x) / 2":       "(data x) / 2",
		"(data x) / n / m":   "(data x) / n / m",
		"(data x * 2) / n":   "data x * 2 / n",
		"(data x.f) / n":     "data x.f / n",
		"(data x[0]) / n":    "data x[0] / n",
		"n / data x":         "n / data x",
		"(data x) * n":       "data x * n",
		"count(data x) / n":  "count(data x) / n",
		"(n / data x) / m":   "(n / data x) / m",
		"data total / count": "data total/count",
	} {
		s.Run(in, func() {
			policy := func(e string) string {
				return "namespace a\n\npolicy p {\n  let v = " + e + "\n}\n"
			}
			s.assertFormats(policy(in), policy(want))
		})
	}
}
