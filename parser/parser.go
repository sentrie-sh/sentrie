// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package parser

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/sentrie-sh/sentrie/lexer"
	"github.com/sentrie-sh/sentrie/tokens"
)

type Parser struct {
	lexer     *lexer.Lexer
	reference string
	current   tokens.Instance
	next      tokens.Instance

	atEof bool // Indicates if the parser has reached the end of the file

	err error

	// Pratt parser function maps
	prefixHandlers          map[tokens.Kind]prefixParser
	infixHandlers           map[tokens.Kind]infixParser
	statementHandlers       map[tokens.Kind]statementParser
	policyStatementHandlers map[tokens.Kind]statementParser
}

// NewParser creates a new parser
func NewParser(input io.Reader, filename string) *Parser {
	lexer := lexer.NewLexer(input, filename)
	parser := &Parser{
		lexer:     lexer,
		reference: filename,
	}

	parser.registerParseFns()

	parser.advance()
	parser.advance()
	return parser
}

// NewParserFromString creates a new parser from a string (convenience function)
func NewParserFromString(input, filename string) *Parser {
	return NewParser(strings.NewReader(input), filename)
}

func (p *Parser) head() tokens.Instance {
	return p.current
}

// advance moves the HEAD to the next token
func (p *Parser) advance() tokens.Instance {
	if p.atEof {
		return tokens.Err(p.current.Range, "cannot advance, already at EOF")
	}
	if p.current.IsOfKind(tokens.Error) {
		p.errorf(p.current.Value)
		return p.current
	}
	current := p.current
	p.current = p.next
	if p.current.Kind == tokens.EOF {
		p.atEof = true
		return current
	}
	p.next = p.lexer.NextToken()
	return current
}

func (p *Parser) advanceExpected(kind tokens.Kind) (tokens.Instance, bool) {
	token := p.current
	if !token.IsOfKind(kind) {
		p.errorf("expected %s, got %s at %s", kind, p.current.Kind, p.current.Range)
		return tokens.Err(p.current.Range, fmt.Sprintf("expected %s, got %s", kind, p.current.Kind)), false
	}
	return p.advance(), true
}

// advanceNameOrKeyword consumes an identifier or a keyword token as a name.
// Keywords are names only in positions where they cannot be read as anything
// else: a segment of an `@scope/name` module path (`@sentrie/string`), a
// constraint name after `@` (`@in`) and a segment after `/` in a declaration or
// type name read by parseFQN (`constraints/in`), a field name after `.`
// (`d.title`), a shape field name (`version: string`), an attachment name
// after `attach` (`attach version as ...`) and a contribution label after
// `contribute <rule> as` (`contribute deny as default ...`). Bare dict literal keys are not
// among them. After `/` in an expression,
// parseInfixExpression reads a keyword as a name through isNameOnlyKeyword.
// Everywhere else a keyword keeps its keyword meaning. On any other token it
// reports `expected <expected>, got <kind>`, so each position names what it
// wanted.
func advanceNameOrKeyword(p *Parser, expected string) (tokens.Instance, bool) {
	if kind, isKeyword := tokens.IsKeyword(p.head().Value); isKeyword && p.head().IsOfKind(kind) {
		return p.advance(), true
	}
	if !p.head().IsOfKind(tokens.Ident) {
		p.errorf("expected %s, got %s at %s", expected, p.current.Kind, p.current.Range)
		return tokens.Err(p.current.Range, fmt.Sprintf("expected %s, got %s", expected, p.current.Kind)), false
	}
	return p.advance(), true
}

// isNameOnlyKeyword reports whether tok is a keyword token that has no prefix
// handler, so it can never start an expression. After `/` in an expression such
// a keyword can only be a name segment. The six keywords that do start one
// (`not`, `true`, `false`, `unknown`, `null`, `transform`) keep that meaning,
// so `a/not b` stays `a / (not b)`.
func (p *Parser) isNameOnlyKeyword(tok tokens.Instance) bool {
	kind, isKeyword := tokens.IsKeyword(tok.Value)
	if !isKeyword || !tok.IsOfKind(kind) {
		return false
	}
	_, startsExpression := p.prefixHandlers[kind]
	return !startsExpression
}

func (p *Parser) expect(kind tokens.Kind) bool {
	if p.current.Kind != kind {
		p.errorf("expected '%s', got %s at %s", kind, p.current.Kind, p.current.Range)
		return false
	}
	_ = p.advance()
	return true
}

func (p *Parser) canExpect(kind tokens.Kind) bool {
	return p.current.Kind == kind
}

func (p *Parser) canExpectAnyOf(kinds ...tokens.Kind) bool {
	for _, kind := range kinds {
		if p.current.Kind == kind {
			return true
		}
	}
	return false
}

func (p *Parser) hasTokens() bool {
	return !p.atEof
}

func (p *Parser) peek() tokens.Instance {
	if p.atEof {
		return tokens.Instance{Kind: tokens.EOF} // Return EOF if at end of file
	}
	return p.next
}

// canStartExpression reports whether t can begin an expression, that is,
// whether a prefix handler is registered for its kind.
func (p *Parser) canStartExpression(t tokens.Instance) bool {
	_, ok := p.prefixHandlers[t.Kind]
	return ok
}

// questionIsNullable decides, with the head on a `?` that follows a type in
// expression position, whether the `?` is the nullable suffix or the ternary
// operator. It is the ternary when the next token can start an expression.
// With braceIsBody set, a `{` does not count: it is the body of a rule
// (`when x is string? {`). Only a right-hand side that starts with a type
// keyword sets it, since that syntax is new; after a bare name, which may be
// a value, `x is y ? {...} : {...}` stays the ternary it always was.
func (p *Parser) questionIsNullable(braceIsBody bool) bool {
	next := p.peek()
	if braceIsBody && next.IsOfKind(tokens.PunctLeftCurly) {
		return true
	}
	return !p.canStartExpression(next)
}

// errorf adds a formatted error
func (p *Parser) errorf(format string, args ...interface{}) {
	p.errorAtf(p.current.Range, format, args...)
}

// errorAtf records an error at rnge, for a construct whose own span is a
// better location than the current token's.
func (p *Parser) errorAtf(rnge tokens.Range, format string, args ...interface{}) {
	format = "parsing error at %s: " + format
	args = append([]any{rnge.String()}, args...)

	p.err = errors.Join(
		p.err,
		fmt.Errorf(format, args...),
	)
}

func (p *Parser) registerPrefix(tokenType tokens.Kind, fn prefixParser) {
	p.prefixHandlers[tokenType] = fn
}

func (p *Parser) registerInfix(tokenType tokens.Kind, fn infixParser) {
	p.infixHandlers[tokenType] = fn
}

func (p *Parser) noPrefixParseFnError(t tokens.Instance) {
	if t.IsOfKind(tokens.Error) {
		// A lexical error, such as a malformed number literal: its value is
		// already the diagnostic, so report it as is.
		p.errorf("%s", t.Value)
		return
	}
	p.errorf("no prefix parse function found for '%s' at %s", t.Value, t.Range)
}
