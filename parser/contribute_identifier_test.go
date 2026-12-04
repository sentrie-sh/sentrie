// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package parser

import (
	"github.com/sentrie-sh/sentrie/ast"
)

// TestContributeStatementIsRejected: the removed statement is no longer
// grammar, so it fails like any unknown word at policy level.
func (s *ParserTestSuite) TestContributeStatementIsRejected() {
	src := "namespace com/ex\npolicy p {\n  rule deny: list[string] = []\n  contribute deny { yield \"x\" }\n}\n"
	_, err := NewParserFromString(src, "old.sentrie").ParseProgram(s.T().Context())
	s.Require().Error(err)
	s.Contains(err.Error(), "old.sentrie:4:3-13: unexpected token 'Ident'", "the error points at the word contribute")
}

// TestContributeIsAnOrdinaryIdentifier: as a rule name, a let name, a fact
// alias and a field it parses with no special meaning.
func (s *ParserTestSuite) TestContributeIsAnOrdinaryIdentifier() {
	stmts := s.parsePolicyBody(`fact contribute: document as contribute
rule contribute_rule = {
  let contribute = 1
  yield contribute + 1
}
rule contribute = contribute_rule
rule field = contribute.contribute == true
export decision of contribute`)

	var names []string
	for _, st := range stmts {
		if r, ok := st.(*ast.RuleStatement); ok {
			names = append(names, r.RuleName)
		}
	}
	s.Equal([]string{"contribute_rule", "contribute", "field"}, names)
}
