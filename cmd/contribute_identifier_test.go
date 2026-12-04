// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package cmd

const contributeStatementPolicy = `namespace com/ex

policy p {
  rule deny: list[string] = []
  contribute deny { yield "x" }
  export decision of deny
}
`

const contributeIdentifierPolicy = `namespace com/ex

policy asAlias {
  fact user: document as contribute
  rule viaAlias = contribute.contribute == true
  export decision of viaAlias
}

policy asRule {
  fact user: document
  rule contribute = user.contribute == true
  rule viaLet = {
    let contribute = 1
    yield contribute + 1 == 2
  }
  export decision of contribute
  export decision of viaLet
}
`

// TestValidateCmdRejectsTheRemovedContributeStatement: a pack that still uses
// the removed statement fails to load with a parse error at the word.
func (s *CmdTestSuite) TestValidateCmdRejectsTheRemovedContributeStatement() {
	dir := s.writeTestPack(contributeStatementPolicy)
	err := runValidateCLI(s.T().Context(), []string{"--pack-location", dir})
	s.Require().Error(err)
	s.Contains(err.Error(), "policy.sentrie:5:3-13: unexpected token 'Ident'")
}

// TestValidateCmdAcceptsContributeAsAnIdentifier: the word names a fact alias,
// a field, a let and an exported rule, and the pack validates.
func (s *CmdTestSuite) TestValidateCmdAcceptsContributeAsAnIdentifier() {
	dir := s.writeTestPack(contributeIdentifierPolicy)
	s.Require().NoError(runValidateCLI(s.T().Context(), []string{"--pack-location", dir}))
}
