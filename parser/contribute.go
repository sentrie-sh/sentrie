// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package parser

import (
	"context"

	"github.com/sentrie-sh/sentrie/ast"
	"github.com/sentrie-sh/sentrie/tokens"
)

// contribute <ident> ['as' fieldName] ['when' expr] expr
func parseContributeStatement(ctx context.Context, parser *Parser) ast.Statement {
	contributeToken, found := parser.advanceExpected(tokens.KeywordContribute)
	if !found {
		return nil
	}
	rnge := contributeToken.Range

	nameToken, found := parser.advanceExpected(tokens.Ident)
	if !found {
		return nil
	}

	// The label may be a keyword (`contribute deny as default ...`): right
	// after `as` a keyword has no other meaning. It is exactly one token, so
	// `contribute deny as when when x { ... }` is the label `when` guarded by
	// `x`.
	var label tokens.Instance
	hasLabel := false
	if parser.canExpect(tokens.KeywordAs) {
		parser.advance() // consume 'as'
		label, found = advanceNameOrKeyword(parser, tokens.Ident.String())
		if !found {
			return nil
		}
		hasLabel = true
	}

	var whenExpr ast.Expression
	if parser.canExpect(tokens.KeywordWhen) {
		parser.advance() // consume 'when'
		whenExpr = parser.parseExpression(ctx, LOWEST)
		if whenExpr == nil {
			return nil
		}
	}

	body := parser.parseExpression(ctx, LOWEST)
	if body == nil {
		return nil
	}
	rnge.To = body.Span().To

	stmt := ast.NewContributeStatement(nameToken.Value, whenExpr, body, rnge)
	if hasLabel {
		stmt.WithName(label.Value, label.Range)
	}
	return stmt
}
