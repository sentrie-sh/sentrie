// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package format

import "github.com/sentrie-sh/sentrie/ast"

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

// A nested statement prints from the first column, with the comments, blank
// lines and heredoc tags of its source.
func (s *FormatTestSuite) TestStatementPrintsOneStatement() {
	src := []byte("namespace a\npolicy p {\n    rule r = {\n      -- why\n      let x = 1\n\n      yield x>0\n    }\n}\n")
	prg, err := parse(s.T().Context(), "t.sentrie", src)
	s.Require().NoError(err)
	policy, ok := prg.Statements[1].(*ast.PolicyStatement)
	s.Require().True(ok)
	got, err := Statement(policy.Statements[0], src)
	s.Require().NoError(err)
	s.Equal("rule r = {\n  -- why\n  let x = 1\n\n  yield x > 0\n}", got)
	_, err = Statement(nil, nil)
	s.Error(err)
}

func (s *FormatTestSuite) TestSourcePrintsDataDeclarations() {
	got, err := Source(s.T().Context(), "t.sentrie", []byte("namespace a\npolicy p {\n"+
		"  data  plain\n  data same as same\n  data roles:dict[list[string]]  as table\n  rule r = true\n}\n"))
	s.Require().NoError(err)
	s.Equal("namespace a\n\npolicy p {\n  data plain\n  data same\n  data roles: dict[list[string]] as table\n  rule r = true\n}\n", string(got))
}
