// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package parser

import (
	"github.com/sentrie-sh/sentrie/ast"
)

func (s *ParserTestSuite) parseData(src string) (*ast.Program, error) {
	return NewParserFromString(src, "test.sentrie").ParseProgram(s.T().Context())
}

// letValue parses `let x = <expr>` in a policy and returns the value.
func (s *ParserTestSuite) letValue(expr string) ast.Expression {
	s.T().Helper()
	prog, err := s.parseData("namespace a\npolicy p {\nlet x = " + expr + "\n}\n")
	s.Require().NoError(err, expr)
	pol, ok := prog.Statements[len(prog.Statements)-1].(*ast.PolicyStatement)
	s.Require().True(ok)
	let, ok := pol.Statements[0].(*ast.VarDeclaration)
	s.Require().True(ok)
	return let.Value
}

func (s *ParserTestSuite) TestParseDataStatementForms() {
	cases := []struct {
		src     string
		typed   string
		def     string
		maxAge  string
		printed string
	}{
		{src: "data roles"},
		{src: "data roles: dict[list[string]]", typed: "dict"},
		{src: `data roles default "data/roles.json"`, def: "data/roles.json"},
		{src: `data roles max_age "30m"`, maxAge: "30m"},
		{src: `data roles: Table default "r.json"`, typed: "Table", def: "r.json"},
		{src: `data roles: Table max_age "1h"`, typed: "Table", maxAge: "1h"},
		{src: `data roles default "r.json" max_age "1h"`, def: "r.json", maxAge: "1h"},
		{src: `data roles: number default "r.json" max_age "1h"`, typed: "number", def: "r.json", maxAge: "1h"},
	}
	for _, tc := range cases {
		s.Run(tc.src, func() {
			prog, err := s.parseData("namespace a\n" + tc.src + "\n")
			s.Require().NoError(err)
			d, ok := prog.Statements[len(prog.Statements)-1].(*ast.DataStatement)
			s.Require().True(ok, "got %T", prog.Statements[len(prog.Statements)-1])
			s.Equal("roles", d.Name)
			s.Equal("data", d.Kind())
			if tc.typed == "" {
				s.Nil(d.Type)
			} else {
				s.Require().NotNil(d.Type)
				s.Contains(d.Type.String(), tc.typed)
			}
			if tc.def == "" {
				s.Nil(d.Default)
			} else {
				s.Require().NotNil(d.Default)
				s.Equal(tc.def, d.Default.Value)
			}
			if tc.maxAge == "" {
				s.Nil(d.MaxAge)
			} else {
				s.Require().NotNil(d.MaxAge)
				s.Equal(tc.maxAge, d.MaxAge.Value)
			}
			// The printed form reads back as the same declaration.
			again, err := s.parseData("namespace a\n" + d.String() + "\n")
			s.Require().NoError(err, d.String())
			s.Equal(d.String(), again.Statements[len(again.Statements)-1].String())
		})
	}
}

func (s *ParserTestSuite) TestParseExportData() {
	prog, err := s.parseData("namespace a\nexport data roles\n")
	s.Require().NoError(err)
	e, ok := prog.Statements[len(prog.Statements)-1].(*ast.ExportDataStatement)
	s.Require().True(ok)
	s.Equal("roles", e.Name)
	s.Equal("export data roles", e.String())
}

func (s *ParserTestSuite) TestParseDataStatementErrors() {
	cases := map[string]string{
		"data":                                "",
		"data 3":                              "",
		"data default":                        "",
		"data roles:":                         "",
		"data roles default":                  "takes a file in the pack",
		"data roles default 3":                "takes a file in the pack",
		"data roles max_age":                  "takes a duration",
		"data roles max_age 30":               "takes a duration",
		`data roles max_age "1m" default "f"`: "'default' must come before 'max_age'",
		"data roles as r":                     "",
		"export data":                         "",
		"export data 3":                       "",
		"export let":                          "expected 'shape', 'derive' or 'data' after export",
	}
	for src, want := range cases {
		s.Run(src, func() {
			_, err := s.parseData("namespace a\n" + src + "\n")
			s.Require().Error(err)
			s.Contains(err.Error(), want)
		})
	}
}

// The policy-level declaration of #169 is gone, and the error says what to
// write instead.
func (s *ParserTestSuite) TestParsePolicyDataStatementPointsToTheNewForm() {
	for src, want := range map[string]string{
		"data roles":                    "move 'data roles' above the policy, and read it here with 'let roles = data roles'",
		"data roles: RoleTable as r":    "move 'data roles' above the policy",
		"data":                          "move 'data <name>' above the policy",
		"fact u: string\n  data limits": "let limits = data limits",
	} {
		s.Run(src, func() {
			_, err := s.parseData("namespace a\npolicy p {\n" + src + "\n}\n")
			s.Require().Error(err)
			s.Contains(err.Error(), "data is declared in a namespace, not in a policy")
			s.Contains(err.Error(), want)
		})
	}
}

// A `/` after `data <name>` extends the name when a name follows it.
func (s *ParserTestSuite) TestParseDataExpressionAndSlash() {
	cases := []struct {
		src     string
		name    string
		divides bool
	}{
		{src: "data roles", name: "roles"},
		{src: "data acme/authz/roles", name: "acme/authz/roles"},
		{src: "data total / n", name: "total/n"},
		{src: "data a / policy", name: "a/policy"},
		{src: "data total / 2", name: "total", divides: true},
		{src: "data a/b / 2", name: "a/b", divides: true},
		{src: "data total / true", name: "total", divides: true},
		{src: "data total / (n)", name: "total", divides: true},
		{src: "(data total) / n", name: "total", divides: true},
		{src: "data total * n", name: "total", divides: true},
	}
	for _, tc := range cases {
		s.Run(tc.src, func() {
			e := s.letValue(tc.src)
			if tc.divides {
				infix, ok := e.(*ast.InfixExpression)
				s.Require().True(ok, "got %T", e)
				e = infix.Left
			}
			read, ok := e.(*ast.DataExpression)
			s.Require().True(ok, "got %T", e)
			s.Equal(tc.name, read.Name.String())
			s.Equal("data "+tc.name, read.String())
		})
	}
}

// `data` and `max_age` are contextual words: everywhere but the places that
// read them they stay ordinary names.
func (s *ParserTestSuite) TestParseDataAndMaxAgeStayNames() {
	for _, expr := range []string{
		"data", "max_age", "data.max_age", "data[0]", "data + max_age", "data / 2", "data(max_age)",
		"(data) => { yield data }", "[data, max_age]", `{"data": data}`,
	} {
		s.Run(expr, func() {
			_, isRead := s.letValue(expr).(*ast.DataExpression)
			s.False(isRead)
		})
	}

	_, err := s.parseData(`namespace a/data
shape S {
  data: string
  max_age: number
}
data data: number max_age "1m"
data max_age max_age "1m"
policy p {
  fact data: document
  fact max_age?: number default 1
  let x = data.data
  let y = data data
  rule r = {
    let data = max_age
    yield data == 1
  }
  export decision of r
}
`)
	s.Require().NoError(err)
}

// A known break: the parser accepts a list without its commas, so `[data x]`,
// once the two elements `data` and `x`, is now one read.
func (s *ParserTestSuite) TestParseDataReadInACommalessList() {
	list, ok := s.letValue("[data x]").(*ast.ListLiteral)
	s.Require().True(ok)
	s.Require().Len(list.Values, 1)
	_, ok = list.Values[0].(*ast.DataExpression)
	s.True(ok, "got %T", list.Values[0])

	list, ok = s.letValue("[data, x]").(*ast.ListLiteral)
	s.Require().True(ok)
	s.Len(list.Values, 2)
}
