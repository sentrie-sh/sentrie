// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package index

import (
	"github.com/sentrie-sh/sentrie/ast"
)

// literalYieldMismatch catches the statically obvious type errors: an
// expression, such as a fact default, that is, or is a block that yields, a
// literal whose kind cannot satisfy want. Anything else is checked against
// the declared type at runtime.
func literalYieldMismatch(body ast.Expression, want ast.TypeRef) (ast.Expression, string, bool) {
	yield := body
	if b, ok := body.(*ast.BlockExpression); ok {
		yield = b.Yield
	}
	var got string
	switch yield.(type) {
	case *ast.StringLiteral:
		got = "string"
	case *ast.IntegerLiteral, *ast.FloatLiteral:
		got = "number"
	case *ast.TrinaryLiteral:
		got = "boolean"
	case *ast.ListLiteral:
		got = "list"
	case *ast.MapLiteral:
		got = "dict"
	case *ast.NullLiteral:
		if ast.IsNullableTypeRef(want) {
			return nil, "", false
		}
		got = "null"
	default:
		return nil, "", false
	}
	var accepts string
	switch ast.UnwrapNullableTypeRef(want).(type) {
	case *ast.StringTypeRef:
		accepts = "string"
	case *ast.NumberTypeRef:
		accepts = "number"
	case *ast.TrinaryTypeRef:
		accepts = "boolean"
	case *ast.ListTypeRef:
		accepts = "list"
	case *ast.RecordTypeRef:
		// A record is a fixed-length list at runtime.
		accepts = "list"
	case *ast.DictTypeRef:
		accepts = "dict"
	default:
		// document, shape and anything else: leave it to the runtime.
		return nil, "", false
	}
	if got == accepts {
		return nil, "", false
	}
	return yield, got, true
}
