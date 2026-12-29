// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package parser

import (
	"context"

	"github.com/sentrie-sh/sentrie/ast"
	"github.com/sentrie-sh/sentrie/tokens"
)

// 'export' ('shape' IDENT | 'derive' IDENT | 'data' IDENT)
func parseExportStatement(ctx context.Context, p *Parser) ast.Statement {
	head := p.head()
	p.advance() // consume 'export'

	if isWord(p.head(), dataKeyword) {
		return parseExportDataAfterExport(p, head)
	}
	switch p.head().Kind {
	case tokens.KeywordShape:
		return parseShapeExportAfterExport(ctx, p, head)
	case tokens.KeywordDerive:
		return parseExportDeriveAfterExport(ctx, p, head)
	default:
		p.errorf("expected 'shape', 'derive' or 'data' after export")
		return nil
	}
}

func parseShapeExportAfterExport(ctx context.Context, p *Parser, exportHead tokens.Instance) ast.Statement {
	if !p.expect(tokens.KeywordShape) {
		return nil
	}
	name, found := p.advanceExpected(tokens.Ident)
	if !found {
		return nil
	}
	return ast.NewShapeExportStatement(name.Value, tokens.Range{
		File: exportHead.Range.File,
		From: exportHead.Range.From,
		To:   name.Range.To,
	})
}

func parseExportDeriveAfterExport(ctx context.Context, p *Parser, exportHead tokens.Instance) ast.Statement {
	if !p.expect(tokens.KeywordDerive) {
		return nil
	}
	name, found := p.advanceExpected(tokens.Ident)
	if !found {
		return nil
	}
	return ast.NewExportDeriveStatement(name.Value, tokens.Range{
		File: exportHead.Range.File,
		From: exportHead.Range.From,
		To:   name.Range.To,
	})
}
