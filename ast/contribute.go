// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package ast

import "github.com/sentrie-sh/sentrie/tokens"

// ContributeStatement is `contribute <rule> [as <name>] [when <expr>] <expr>`:
// one incremental contribution to a rule declared with `rule` in the same
// policy. Name is the optional label that identifies the check in a rule
// result; it is empty for an anonymous contribution.
type ContributeStatement struct {
	*baseNode
	RuleName string
	// Name is the label after `as`, or empty when the contribution is anonymous.
	Name string
	// NameRange is the label token's range; zero when Name is empty.
	NameRange tokens.Range
	When      Expression
	Body      Expression
}

func NewContributeStatement(ruleName string, whenExpr Expression, bodyExpr Expression, ssp tokens.Range) *ContributeStatement {
	return &ContributeStatement{
		baseNode: &baseNode{
			Rnge:  ssp,
			Kind_: "contribute_statement",
		},
		RuleName: ruleName,
		When:     whenExpr,
		Body:     bodyExpr,
	}
}

// WithName labels the contribution and returns it.
func (c *ContributeStatement) WithName(name string, at tokens.Range) *ContributeStatement {
	c.Name = name
	c.NameRange = at
	return c
}

func (c ContributeStatement) String() string {
	if c.Name != "" {
		return "contribute " + c.RuleName + " as " + c.Name
	}
	return "contribute " + c.RuleName
}

func (c ContributeStatement) statementNode() {}

var _ Statement = &ContributeStatement{}
var _ Node = &ContributeStatement{}
