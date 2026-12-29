// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package parser

import (
	"context"

	"github.com/sentrie-sh/sentrie/ast"
	"github.com/sentrie-sh/sentrie/tokens"
)

func (p *Parser) registerStatementHandler(tokenType tokens.Kind, fn statementParser) {
	p.statementHandlers[tokenType] = fn
}

func parseStatement(ctx context.Context, p *Parser) ast.Statement {
	switch p.head().Kind {
	case tokens.KeywordTitle, tokens.KeywordDescription, tokens.KeywordVersion, tokens.KeywordTag:
		p.errorf("'%s' is only allowed inside a policy", p.head().Kind)
		return nil
	}
	if isWord(p.head(), dataKeyword) {
		return parseDataStatement(ctx, p)
	}
	if handler, ok := p.statementHandlers[p.head().Kind]; ok {
		return handler(ctx, p)
	}
	p.errorf("unexpected token '%s'", p.head().Kind)
	return nil
}
