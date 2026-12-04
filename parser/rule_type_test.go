// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package parser

import (
	"github.com/sentrie-sh/sentrie/ast"
)

// parsePolicyBody parses a one-policy program and returns the policy's statements.
func (s *ParserTestSuite) parsePolicyBody(body string) []ast.Statement {
	src := "namespace com/ex\npolicy p {\n" + body + "\n}\n"
	prog, err := NewParserFromString(src, "rule_type.sentrie").ParseProgram(s.T().Context())
	s.Require().NoError(err)
	for _, stmt := range prog.Statements {
		if p, ok := stmt.(*ast.PolicyStatement); ok {
			return p.Statements
		}
	}
	s.FailNow("no policy statement")
	return nil
}

func (s *ParserTestSuite) TestParseRuleDeclaredType() {
	stmts := s.parsePolicyBody(`rule deny: list[string] = []
rule plain = true`)
	s.Require().Len(stmts, 2)

	typed, ok := stmts[0].(*ast.RuleStatement)
	s.Require().True(ok)
	s.Equal("deny", typed.RuleName)
	s.Require().NotNil(typed.Type)
	s.Equal("list[string]", typed.Type.String())

	plain, ok := stmts[1].(*ast.RuleStatement)
	s.Require().True(ok)
	s.Nil(plain.Type)
}
