// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package format

import "github.com/sentrie-sh/sentrie/ast"

func (s *FormatTestSuite) TestExpressionPrintsOnItsOwn() {
	prg, err := parse(s.T().Context(), "t.sentrie", []byte("namespace a\npolicy p {\n  rule r = default (1+2)*3 { yield 1 }\n}\n"))
	s.Require().NoError(err)
	policy, ok := prg.Statements[1].(*ast.PolicyStatement)
	s.Require().True(ok)
	rule, ok := policy.Statements[0].(*ast.RuleStatement)
	s.Require().True(ok)
	got, err := Expression(rule.Default)
	s.Require().NoError(err)
	s.Equal("(1 + 2) * 3", got)
}

// TestTypeRefKeepsConstraints covers the forms ast.TypeRef.String() shortens.
func (s *FormatTestSuite) TestTypeRefKeepsConstraints() {
	for _, typ := range []string{
		"number @min(1) @max(3)",
		"list[string @length(2)]?",
		"string @minlength(1) | dict[number @min(0)]?",
		"record[a/b/Shape, boolean]",
	} {
		prg, err := parse(s.T().Context(), "t.sentrie", []byte("namespace a\nshape S "+typ+"\n"))
		s.Require().NoError(err)
		shape, ok := prg.Statements[1].(*ast.ShapeStatement)
		s.Require().True(ok)
		got, err := TypeRef(shape.Simple)
		s.Require().NoError(err)
		s.Equal(typ, got)
	}
	_, err := TypeRef(nil)
	s.Error(err)
}
