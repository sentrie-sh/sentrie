// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package index

import (
	"fmt"
	"strings"

	"github.com/sentrie-sh/sentrie/ast"
	"github.com/sentrie-sh/sentrie/parser"
)

// parsedReferences returns the references of the sources, each being a file of
// its own.
func (s *IndexTestSuite) parsedReferences(sources ...string) []Reference {
	s.T().Helper()
	ctx := s.T().Context()
	idx := CreateIndex()
	s.Require().NoError(idx.SetPack(ctx, dataTestPack()))
	for i, src := range sources {
		prog, err := parser.NewParserFromString(src, fmt.Sprintf("%d.sentrie", i)).ParseProgram(ctx)
		s.Require().NoError(err)
		s.Require().NoError(idx.AddProgram(ctx, prog))
	}
	s.Require().NoError(idx.Validate(ctx))
	refs, err := idx.References(ctx)
	s.Require().NoError(err)
	return refs
}

// references returns the references of the sources as "from -> to @line:column".
func (s *IndexTestSuite) references(sources ...string) []string {
	s.T().Helper()
	name := func(decl any) string {
		switch d := decl.(type) {
		case *Rule:
			return "rule " + d.Name
		case *Shape:
			return "shape " + d.Name
		case *Derive:
			return "derive " + d.Name
		case *ast.VarDeclaration:
			return "let " + d.Name
		case *ast.FactStatement:
			return "fact " + d.Name
		case *ast.DataStatement:
			return "data " + d.Name
		}
		return fmt.Sprintf("%T", decl)
	}
	out := []string{}
	for _, r := range s.parsedReferences(sources...) {
		out = append(out, fmt.Sprintf("%s -> %s @%d:%d", name(r.From), name(r.To), r.At.From.Line, r.At.From.Column))
	}
	return out
}

// Each body is the third line of a policy with a fact, a let, a rule and a
// derive to name.
func (s *IndexTestSuite) TestReferencesResolveNamesAsTheRuntimeDoes() {
	for name, tc := range map[string]struct {
		body string
		want []string
	}{
		"fact by alias":                {`f == 1`, []string{"rule r -> fact given"}},
		"policy let":                   {`l == 1`, []string{"rule r -> let l"}},
		"rule":                         {`other`, []string{"rule r -> rule other"}},
		"derive call":                  {`d(1) == 1`, []string{"rule r -> derive d"}},
		"derive as a value":            {`any([1], d)`, []string{"rule r -> derive d"}},
		"block let hides a policy let": {`{ let l = 2 yield l == 2 }`, nil},
		"block let hides a rule":       {`{ let other = true yield other }`, nil},
		"block let does not hide fact": {`{ let f = 2 yield f == 1 }`, []string{"rule r -> fact given"}},
		"parameter hides a fact":       {`any([1], (f) => { yield f == 1 })`, nil},
		"parameter hides, block let":   {`any([1], (f) => { let f = 2 yield f == 1 })`, nil},
		"scope ends with the lambda":   {`any([1], (l) => { yield l == 1 }) and l == 1`, []string{"rule r -> let l"}},
		"module alias":                 {`l.sha256("x") == "y"`, nil},
		"map key and field":            {`{"f": 1}.other == f`, []string{"rule r -> fact given"}},
		"pipeline used twice":          {`(f |> d2(#, #)) == 1`, []string{"rule r -> fact given", "rule r -> derive d2"}},
		"cast to a shape":              {`(f as S) == 1`, []string{"rule r -> fact given", "rule r -> shape S"}},
		"is a shape":                   {`f is S`, []string{"rule r -> fact given", "rule r -> shape S"}},
	} {
		s.Run(name, func() {
			refs := s.references(strings.Replace(`namespace a/b
shape S number
derive d = (n: number) => { yield n }
derive d2 = (n: number, m: number) => { yield n }
policy p {
  fact given: number as f
  use { sha256 } from @sentrie/hash as l
  let l = 1
  rule other = true
  rule r = BODY
  export decision of r
}
`, "BODY", tc.body, 1))
			var got []string
			for _, ref := range refs {
				ref, _, _ = strings.Cut(ref, " @")
				got = append(got, ref)
			}
			s.Equal(tc.want, got)
		})
	}
}

// The runtime needs three segments to read a slash callee as a derive's FQN.
func (s *IndexTestSuite) TestReferencesIgnoreATwoSegmentCallee() {
	s.Empty(s.references("namespace a\nderive d = (n: number) => { yield n }\npolicy p {\n  rule r = a/d(1) == 1\n  export decision of r\n}\n"))
}

func (s *IndexTestSuite) TestReferencesAreAttributedAndLocated() {
	s.Equal([]string{
		"shape T -> shape S @3:14",
		"shape T -> shape S @3:26",
		"derive d -> shape S @4:16",
		"derive d -> shape S @4:20",
		"derive e -> derive d @5:35",
		"fact x -> shape T @7:16",
		"fact y -> derive d @8:27",
		"data roles -> shape S @9:20",
		"let l -> shape S @10:10",
		"let l -> data roles @10:14",
		"rule r -> shape S @11:11",
		"rule r -> fact x @11:33",
		"rule r -> rule q @11:50",
		"rule r -> let l @11:60",
		"rule r -> fact y @13:38",
		"rule i -> rule r @4:12",
		"rule i -> derive d @4:51",
	}, s.references(`namespace a/b
shape S { n: number }
shape T with S { m: list[S?] }
derive d = (v: S): S => { yield v }
derive e = (v: number) => { yield d({"n": v}).n }
policy p {
  fact x: list[T]
  fact y?: number default d({"n": 1}).n
  data roles: dict[S]
  let l: S = roles["x"]
  rule r: S = default null when x is defined and q { yield l }
  rule q = true
  export decision of r attach why as y
}
export derive d
`, `namespace c
policy p2 {
  fact n: number
  rule i = import decision r from a/b/p with y as a/b/d({"n": 1}).n
  export decision of i
}
`))
}

// A namespace derive is checked under a stand-in policy, which is not reported.
func (s *IndexTestSuite) TestReferencesCarryThePolicyOfTheirSource() {
	refs := s.parsedReferences(`namespace a
shape S { n: number }
derive c = (n: number) => { yield n }
derive d = (v: number) => { yield c(v) }
policy p {
  shape W { n: number }
  shape V with W { m: number }
  rule r = true
  export decision of r
}
`)
	s.Require().Len(refs, 2)
	s.Nil(refs[0].Policy, "a call in a namespace derive")
	s.Require().NotNil(refs[1].Policy, "a shape composed inside a policy")
	s.Equal("p", refs[1].Policy.Name)
}
