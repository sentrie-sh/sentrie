// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package parser

import (
	"context"

	"github.com/sentrie-sh/sentrie/ast"
	"github.com/sentrie-sh/sentrie/tokens"
)

// `data` and `max_age` are contextual words, not lexer keywords, so facts,
// lets, fields and parameters may still be called that. `data` starts a
// declaration at the head of a namespace statement and after `export`, where a
// bare identifier is otherwise never valid, and a read when another identifier
// follows it in an expression. The grammar has no two adjacent identifiers
// there, but the parser accepts a list or an argument list without its commas,
// so `[data x]`, once two elements, is now one read.
const (
	dataKeyword   = "data"
	maxAgeKeyword = "max_age"
)

func isWord(t tokens.Instance, word string) bool {
	return t.IsOfKind(tokens.Ident) && t.Value == word
}

// 'data' @ident ( ':' <type> )? ( 'default' @string )? ( 'max_age' @string )?
func parseDataStatement(ctx context.Context, p *Parser) ast.Statement {
	rnge := p.advance().Range // consume 'data'

	name, found := p.advanceExpected(tokens.Ident)
	if !found {
		return nil
	}
	rnge.To = name.Range.To

	var typ ast.TypeRef
	if p.canExpect(tokens.PunctColon) {
		p.advance() // consume ':'
		typ = parseTypeRef(ctx, p)
		if typ == nil {
			return nil
		}
		rnge.To = typ.Span().To
	}

	var def, maxAge *ast.StringLiteral
	if p.canExpect(tokens.KeywordDefault) {
		if def = parseDataClause(p, "a file in the pack"); def == nil {
			return nil
		}
		rnge.To = def.Span().To
	}
	if isWord(p.head(), maxAgeKeyword) {
		if maxAge = parseDataClause(p, `a duration such as "30m"`); maxAge == nil {
			return nil
		}
		rnge.To = maxAge.Span().To
	}
	if p.canExpect(tokens.KeywordDefault) {
		p.errorf("'default' must come before 'max_age'")
		return nil
	}

	return ast.NewDataStatement(name.Value, typ, def, maxAge, rnge)
}

// parseDataClause consumes a clause's word and the string that follows it.
func parseDataClause(p *Parser, what string) *ast.StringLiteral {
	word := p.advance()
	if !p.canExpect(tokens.String) {
		p.errorf("'%s' of a data declaration takes %s, as a string", word.Value, what)
		return nil
	}
	value := p.advance()
	return ast.NewStringLiteral(value.Value, value.Range).(*ast.StringLiteral)
}

// parsePolicyDataStatement rejects the policy-level declaration of #169, which
// namespace-level declarations replaced (#339).
func parsePolicyDataStatement(p *Parser) ast.Statement {
	p.advance() // consume 'data'
	name := "<name>"
	if p.head().IsOfKind(tokens.Ident) {
		name = p.head().Value
	}
	p.errorf("data is declared in a namespace, not in a policy: move 'data %s' above the policy, and read it here with 'let %s = data %s'", name, name, name)
	return nil
}

// 'export' 'data' @ident
func parseExportDataAfterExport(p *Parser, exportHead tokens.Instance) ast.Statement {
	p.advance() // consume 'data'
	name, found := p.advanceExpected(tokens.Ident)
	if !found {
		return nil
	}
	return ast.NewExportDataStatement(name.Value, tokens.Range{
		File: exportHead.Range.File,
		From: exportHead.Range.From,
		To:   name.Range.To,
	})
}

// 'data' @ident ( '/' @ident )*
//
// A `/` belongs to the name when an identifier or a name-only keyword follows
// it, as in a slash-qualified derive call, so dividing by a name needs
// parentheses: `(data total) / n`. `data total / 2` is a division.
func parseDataExpression(ctx context.Context, p *Parser) ast.Expression {
	head := p.advance() // consume 'data'
	first := p.advance()
	parts := []string{first.Value}
	rnge := first.Range
	for p.canExpect(tokens.TokenDiv) && (p.peek().IsOfKind(tokens.Ident) || p.isNameOnlyKeyword(p.peek())) {
		p.advance() // consume '/'
		segment := p.advance()
		parts = append(parts, segment.Value)
		rnge.To = segment.Range.To
	}
	name := ast.NewFQN(parts, rnge)
	return ast.NewDataExpression(&name, tokens.Range{File: head.Range.File, From: head.Range.From, To: rnge.To})
}
