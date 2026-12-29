// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package parser

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/sentrie-sh/sentrie/ast"
	"github.com/sentrie-sh/sentrie/tokens"
	"github.com/sentrie-sh/sentrie/trinary"
)

func parseNullLiteral(ctx context.Context, p *Parser) ast.Expression {
	token := p.advance()
	if token.Kind != tokens.KeywordNull {
		p.err = fmt.Errorf("expected `null` literal, got %s at line %d, column %d", token.Kind, token.Range.From.Line, token.Range.From.Column)
		return nil
	}
	return ast.NewNullLiteral(token.Range)
}

func parseTrinaryLiteral(ctx context.Context, p *Parser) ast.Expression {
	token := p.advance()
	tristateValue := trinary.FromToken(token)
	return ast.NewTrinaryLiteral(tristateValue, token.Range)
}

func parseIdentifier(ctx context.Context, p *Parser) ast.Expression {
	if isWord(p.head(), dataKeyword) && p.peek().IsOfKind(tokens.Ident) {
		return parseDataExpression(ctx, p)
	}
	token := p.advance()
	return ast.NewIdentifier(token.Value, token.Range)
}

func parsePipelineHoleExpression(ctx context.Context, p *Parser) ast.Expression {
	token := p.advance()
	return ast.NewPipelineHoleExpression(token.Range)
}

func parseIntegerLiteral(ctx context.Context, p *Parser) ast.Expression {
	token := p.advance()
	value, err := strconv.ParseInt(token.Value, 10, 64)
	if err != nil {
		p.errorf("invalid integer literal %q at %s: %w", token.Value, token.Range.From, err)
		return nil
	}
	return ast.NewIntegerLiteral(value, token.Range)
}

// parseIntegerValueLiteral parses an integer token where a value is expected.
// An integer outside the int64 range becomes a float literal, the same rule
// JSON facts follow (#166). Places that need a real integer, such as a
// memoization TTL, call parseIntegerLiteral, which rejects it.
func parseIntegerValueLiteral(ctx context.Context, p *Parser) ast.Expression {
	token := p.head()
	if _, err := strconv.ParseInt(token.Value, 10, 64); errors.Is(err, strconv.ErrRange) {
		if f, ferr := strconv.ParseFloat(token.Value, 64); ferr == nil {
			p.advance()
			return ast.NewFloatLiteral(f, token.Range)
		}
	}
	return parseIntegerLiteral(ctx, p)
}

func parseStringLiteral(ctx context.Context, p *Parser) ast.Expression {
	token := p.advance()
	return ast.NewStringLiteral(token.Value, token.Range)
}

func parseFloatLiteral(ctx context.Context, p *Parser) ast.Expression {
	token := p.advance()
	value, err := strconv.ParseFloat(token.Value, 64)
	if err != nil {
		p.errorAtf(token.Range, "invalid float literal %q: %w", token.Value, err)
		return nil
	}
	return ast.NewFloatLiteral(value, token.Range)
}
