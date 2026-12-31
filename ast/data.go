// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package ast

import (
	"strconv"

	"github.com/sentrie-sh/sentrie/tokens"
)

// DataStatement declares, at namespace scope, data the pack needs from outside
// its code: `data <name> (':' <type>)? ('default' <string>)? ('max_age' <string>)?`.
type DataStatement struct {
	*baseNode
	Name    string
	Type    TypeRef        // nil when absent: any JSON value is accepted
	Default *StringLiteral // file in the pack that supplies the value; nil when absent
	MaxAge  *StringLiteral // how stale the value may get, as a Go duration; nil for no limit
}

func NewDataStatement(name string, typeRef TypeRef, def, maxAge *StringLiteral, ssp tokens.Range) *DataStatement {
	return &DataStatement{
		baseNode: &baseNode{
			Rnge:  ssp,
			Kind_: "data",
		},
		Name:    name,
		Type:    typeRef,
		Default: def,
		MaxAge:  maxAge,
	}
}

func (d DataStatement) String() string {
	s := "data " + d.Name
	if d.Type != nil {
		s += ": " + d.Type.String()
	}
	if d.Default != nil {
		s += " default " + strconv.Quote(d.Default.Value)
	}
	if d.MaxAge != nil {
		s += " max_age " + strconv.Quote(d.MaxAge.Value)
	}
	return s
}

func (d DataStatement) statementNode() {}

// ExportDataStatement lets every namespace of the pack read a declaration:
// `export data <name>`.
type ExportDataStatement struct {
	*baseNode
	Name string
}

func NewExportDataStatement(name string, ssp tokens.Range) *ExportDataStatement {
	return &ExportDataStatement{
		baseNode: &baseNode{
			Rnge:  ssp,
			Kind_: "export_data",
		},
		Name: name,
	}
}

func (e *ExportDataStatement) statementNode() {}

func (e *ExportDataStatement) String() string {
	return "export data " + e.Name
}

// DataExpression reads a data declaration: `data <name>`. A bare name is a
// declaration of the namespace the expression is written in, a qualified one
// (`data acme/authz/roles`) of the namespace it names.
type DataExpression struct {
	*baseNode
	Name *FQN
}

func NewDataExpression(name *FQN, ssp tokens.Range) *DataExpression {
	return &DataExpression{
		baseNode: &baseNode{
			Rnge:  ssp,
			Kind_: "data_read",
		},
		Name: name,
	}
}

func (d *DataExpression) String() string {
	return "data " + d.Name.String()
}

func (d *DataExpression) expressionNode() {}

var (
	_ Statement  = (*DataStatement)(nil)
	_ Statement  = (*ExportDataStatement)(nil)
	_ Expression = (*DataExpression)(nil)
)
