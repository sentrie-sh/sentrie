// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"github.com/sentrie-sh/sentrie/box"
	"github.com/sentrie-sh/sentrie/trinary"
)

const ruleTypeSrc = `namespace com/ex

policy pol {
  fact user: document as user

  -- a typed rule whose body conforms
  rule names: list[string] = ["a", "b"]

  -- a typed rule whose own body has the wrong type
  rule badbase: list[string] = "nope"

  -- a typed rule whose own default has the wrong type
  rule baddefault: list[string] = default "nope" when false { yield [] }

  -- a typed rule whose computed body has the wrong element type
  rule badelem: list[string] = [user.id]

  -- a list constraint applies to the rule's value
  rule nonempty: list[string]@not_empty() = []

  export decision of names
  export decision of badbase
  export decision of baddefault
  export decision of badelem
  export decision of nonempty
}
`

// TestTypedRuleChecksItsValue: a rule's body and default are checked against
// its declared type, and a mismatch fails the rule with Unknown rather than
// reporting the value.
func (s *RuntimeTestSuite) TestTypedRuleChecksItsValue() {
	_, exec := s.mustBuildDeriveExecutor(s.T().Context(), deriveTestProgram{name: "rule_type.sentrie", src: ruleTypeSrc})
	ctx := s.T().Context()
	facts := map[string]any{"user": map[string]any{"id": 7}}

	out, err := exec.ExecRule(ctx, "com/ex", "pol", "names", facts)
	s.Require().NoError(err)
	s.Equal(box.List([]box.Value{box.String("a"), box.String("b")}), out.Decision.Value)

	for _, rule := range []string{"badbase", "baddefault", "badelem", "nonempty"} {
		s.Run(rule, func() {
			out, err := exec.ExecRule(ctx, "com/ex", "pol", rule, facts)
			s.Require().Error(err)
			s.Equal(trinary.Unknown, out.Decision.State)
			s.Equal(box.Trinary(trinary.Unknown), out.Decision.Value)
		})
	}
}

const scoreRuleSrc = `namespace com/ex

policy pol {
  fact user: document as user

  rule score: number = user.value
  rule scoreDefault: number = default "high" when false { yield 2 }
  rule untyped = user.value

  export decision of score
  export decision of scoreDefault
  export decision of untyped
}
`

// TestTypedRuleRejectsAValueOfTheWrongType: a number rule whose body yields a
// string fails with the type error and reports unknown, while the same body
// with a conforming value evaluates, and an untyped rule still accepts either.
func (s *RuntimeTestSuite) TestTypedRuleRejectsAValueOfTheWrongType() {
	_, exec := s.mustBuildDeriveExecutor(s.T().Context(), deriveTestProgram{name: "score.sentrie", src: scoreRuleSrc})
	ctx := s.T().Context()

	out, err := exec.ExecRule(ctx, "com/ex", "pol", "score", map[string]any{"user": map[string]any{"value": "high"}})
	s.Require().ErrorContains(err, "value high is not a number")
	s.Equal(trinary.Unknown, out.Decision.State)

	out, err = exec.ExecRule(ctx, "com/ex", "pol", "scoreDefault", map[string]any{"user": map[string]any{}})
	s.Require().ErrorContains(err, "value high is not a number")
	s.Equal(trinary.Unknown, out.Decision.State)

	out, err = exec.ExecRule(ctx, "com/ex", "pol", "score", map[string]any{"user": map[string]any{"value": 7}})
	s.Require().NoError(err)
	s.Equal("7", out.Decision.Value.String(), "a conforming value is reported")

	_, err = exec.ExecRule(ctx, "com/ex", "pol", "untyped", map[string]any{"user": map[string]any{"value": "high"}})
	s.Require().NoError(err)
}
