// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package parser

import (
	"github.com/sentrie-sh/sentrie/ast"
	"github.com/sentrie-sh/sentrie/tokens"
)

// parsePolicyBody parses a one-policy program and returns the policy's statements.
func (s *ParserTestSuite) parsePolicyBody(body string) []ast.Statement {
	src := "namespace com/ex\npolicy p {\n" + body + "\n}\n"
	prog, err := NewParserFromString(src, "contribute.sentrie").ParseProgram(s.T().Context())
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

func (s *ParserTestSuite) TestParseContributeStatement() {
	stmts := s.parsePolicyBody(`rule deny: list[string] = []
contribute deny when user.disabled { yield "user disabled" }
contribute deny { yield "always" }`)
	s.Require().Len(stmts, 3)

	guarded, ok := stmts[1].(*ast.ContributeStatement)
	s.Require().True(ok)
	s.Equal("deny", guarded.RuleName)
	s.Require().NotNil(guarded.When)
	s.IsType(&ast.BlockExpression{}, guarded.Body)
	s.Equal("contribute_statement", guarded.Kind())

	unguarded, ok := stmts[2].(*ast.ContributeStatement)
	s.Require().True(ok)
	s.Nil(unguarded.When)
	s.IsType(&ast.BlockExpression{}, unguarded.Body)
}

func (s *ParserTestSuite) TestParseContributeErrors() {
	for name, body := range map[string]string{
		"missing rule name": `contribute when x { yield 1 }`,
		"missing body":      `contribute deny when x`,
		"bad rule type":     `rule deny: = []`,
	} {
		s.Run(name, func() {
			src := "namespace com/ex\npolicy p {\n" + body + "\n}\n"
			_, err := NewParserFromString(src, "contribute.sentrie").ParseProgram(s.T().Context())
			s.Error(err)
		})
	}
}

func (s *ParserTestSuite) TestContributeIsPolicyScopeOnly() {
	_, err := NewParserFromString("namespace com/ex\ncontribute deny { yield 1 }\n", "contribute.sentrie").ParseProgram(s.T().Context())
	s.Error(err)
}

func (s *ParserTestSuite) TestParseNamedContributeStatement() {
	stmts := s.parsePolicyBody(`rule deny: list[string] = []
contribute deny as plain { yield "a" }
contribute deny as guarded when user.disabled { yield "b" }
contribute deny as default { yield "c" }
contribute deny as when when x { yield "d" }
contribute deny as cast when (x as number) > 1 { yield "e" }
contribute deny as castbody { yield y as string }
contribute deny { yield "anon" }`)
	s.Require().Len(stmts, 8)

	type want struct {
		name     string
		hasWhen  bool
		hasRange bool
	}
	for i, w := range []want{
		{"plain", false, true},
		{"guarded", true, true},
		{"default", false, true},
		{"when", true, true},
		{"cast", true, true},
		{"castbody", false, true},
		{"", false, false},
	} {
		c, ok := stmts[i+1].(*ast.ContributeStatement)
		s.Require().True(ok, i)
		s.Equal("deny", c.RuleName, i)
		s.Equal(w.name, c.Name, i)
		s.Equal(w.hasWhen, c.When != nil, i)
		s.Equal(w.hasRange, c.NameRange != tokens.Range{}, i)
		s.IsType(&ast.BlockExpression{}, c.Body, i)
	}
}

func (s *ParserTestSuite) TestParseNamedContributeErrors() {
	for name, c := range map[string]struct{ body, want string }{
		"label without a name":    {`contribute deny as { yield 1 }`, "expected Ident, got LeftBrace"},
		"label is a literal":      {`contribute deny as "lbl" { yield 1 }`, "expected Ident, got String"},
		"two labels":              {`contribute deny as a as b { yield 1 }`, "no prefix parse function found for 'as'"},
		"label then missing body": {`contribute deny as lbl when x`, "no prefix parse function found for '}'"},
	} {
		s.Run(name, func() {
			src := "namespace com/ex\npolicy p {\n" + c.body + "\n}\n"
			_, err := NewParserFromString(src, "contribute.sentrie").ParseProgram(s.T().Context())
			s.Require().Error(err)
			s.ErrorContains(err, c.want)
		})
	}
}
