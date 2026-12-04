// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package ast

import "github.com/sentrie-sh/sentrie/tokens"

func (s *AstTestSuite) TestContributeStatementName() {
	body := NewTrinaryLiteral(0, tokens.Range{})

	anon := NewContributeStatement("deny", nil, body, tokens.Range{})
	s.Empty(anon.Name)
	s.Equal("contribute deny", anon.String())

	at := tokens.Range{File: "p.sentrie", From: tokens.Pos{Line: 3, Column: 20}, To: tokens.Pos{Line: 3, Column: 36}}
	named := NewContributeStatement("deny", nil, body, tokens.Range{}).WithName("account_disabled", at)
	s.Equal("account_disabled", named.Name)
	s.Equal(at, named.NameRange)
	s.Equal("contribute deny as account_disabled", named.String())
}
