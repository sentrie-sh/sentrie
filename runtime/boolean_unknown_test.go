// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"github.com/sentrie-sh/sentrie/trinary"
)

const booleanUnknownSrc = `namespace com/ex

policy pol {
  fact flag: boolean
  fact tri: trinary
  fact maybe?: boolean

  let b: boolean = flag
  let t: trinary = tri

  rule boolFact = { yield flag }
  rule boolLetFromFact: boolean = flag
  rule triLetFromFact: trinary = tri
  rule unknownBoolRule: boolean = unknown
  rule unknownTriRule: trinary = unknown
  rule trueBoolRule: boolean = true
  rule falseBoolRule: boolean = false
  rule castBool = { yield (tri as boolean) }
  rule castTri = { yield (tri as trinary) }

  -- a guard that does not hold, with no default, produces no value to check
  rule skipped: boolean = when false { yield true }

  export decision of boolFact
  export decision of boolLetFromFact
  export decision of triLetFromFact
  export decision of unknownBoolRule
  export decision of unknownTriRule
  export decision of trueBoolRule
  export decision of falseBoolRule
  export decision of castBool
  export decision of castTri
  export decision of skipped
}
`

func (s *RuntimeTestSuite) booleanUnknownExec() *executorImpl {
	_, exec := s.mustBuildDeriveExecutor(s.T().Context(), deriveTestProgram{name: "boolean_unknown.sentrie", src: booleanUnknownSrc})
	return exec
}

// TestBooleanRejectsUnknown: `boolean` accepts true and false and rejects
// unknown on facts and rule return types, while `trinary` still accepts it
// (#144).
func (s *RuntimeTestSuite) TestBooleanRejectsUnknown() {
	exec := s.booleanUnknownExec()
	ctx := s.T().Context()
	facts := func(flag, tri any) map[string]any { return map[string]any{"flag": flag, "tri": tri} }

	for name, c := range map[string]struct {
		rule string
		in   map[string]any
		want trinary.Value
	}{
		"boolean fact true":       {"boolFact", facts(true, true), trinary.True},
		"boolean fact false":      {"boolFact", facts(false, true), trinary.False},
		"trinary fact unknown":    {"triLetFromFact", facts(true, trinary.Unknown), trinary.Unknown},
		"boolean rule true":       {"trueBoolRule", facts(true, true), trinary.True},
		"boolean rule false":      {"falseBoolRule", facts(true, true), trinary.False},
		"trinary rule unknown":    {"unknownTriRule", facts(true, true), trinary.Unknown},
		"cast unknown to trinary": {"castTri", facts(true, trinary.Unknown), trinary.Unknown},
		"cast true to boolean":    {"castBool", facts(true, true), trinary.True},
	} {
		s.Run(name, func() {
			out, err := exec.ExecRule(ctx, "com/ex", "pol", c.rule, c.in)
			s.Require().NoError(err)
			s.Equal(c.want, out.Decision.State)
		})
	}

	for name, c := range map[string]struct {
		rule string
		in   map[string]any
		msg  string
	}{
		"boolean fact unknown":           {"boolFact", facts(trinary.Unknown, true), "not a boolean"},
		"boolean rule from unknown fact": {"boolLetFromFact", facts(trinary.Unknown, true), "not a boolean"},
		"boolean rule returning unknown": {"unknownBoolRule", facts(true, true), "use trinary to allow unknown"},
		"cast unknown to boolean":        {"castBool", facts(true, trinary.Unknown), "not a boolean"},
	} {
		s.Run(name, func() {
			out, err := exec.ExecRule(ctx, "com/ex", "pol", c.rule, c.in)
			s.Require().Error(err)
			s.Contains(err.Error(), c.msg)
			s.Equal(trinary.Unknown, out.Decision.State)
		})
	}
}

// TestBooleanRuleSkippedGuardReportsUnknown: a boolean rule whose guard does
// not hold and that has no default produces no value, so it reports unknown
// instead of failing its own type (#144).
func (s *RuntimeTestSuite) TestBooleanRuleSkippedGuardReportsUnknown() {
	out, err := s.booleanUnknownExec().ExecRule(s.T().Context(), "com/ex", "pol", "skipped",
		map[string]any{"flag": true, "tri": true})
	s.Require().NoError(err)
	s.Equal(trinary.Unknown, out.Decision.State)
}
