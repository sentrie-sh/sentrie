// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"encoding/json"

	"github.com/sentrie-sh/sentrie/box"
	"github.com/sentrie-sh/sentrie/runtime/trace"
	"github.com/sentrie-sh/sentrie/trinary"
)

const namedContributeSrc = `namespace com/ex

policy named {
  fact user: document as user

  -- list rule: every outcome, a named check next to an anonymous one
  rule deny: list[string] = ["base"]
  contribute deny as disabled when user.disabled { yield "same" }
  contribute deny { yield "anon" }
  contribute deny as suspended { yield user.reason }
  contribute deny as never when false { yield "never" }
  contribute deny as missing_guard when user.nothing { yield "x" }
  contribute deny as null_guard when user.nul { yield "x" }
  contribute deny as unknown_guard when unknown { yield "x" }
  contribute deny as default { yield "kw" }
  export decision of deny

  -- two named checks with identical text, declared in either order
  rule order1: list[string] = ["b1", "b2"]
  contribute order1 as first { yield "dup" }
  contribute order1 { yield "anon" }
  contribute order1 as second { yield "dup" }
  export decision of order1

  rule order2: list[string] = ["b1", "b2"]
  contribute order2 as second { yield "dup" }
  contribute order2 { yield "anon" }
  contribute order2 as first { yield "dup" }
  export decision of order2

  -- the first element of an empty base sits at index zero
  rule zero: list[string] = []
  contribute zero as only { yield "x" }
  export decision of zero

  -- boolean rule: a false grant is applied with state false
  rule allow: boolean = false
  contribute allow as admin when user.admin { yield true }
  contribute allow as owner { yield user.is_owner }
  contribute allow as staff { yield user.staff }
  export decision of allow

  -- trinary rule: an unknown yield is applied
  rule review: trinary = false
  contribute review as maybe { yield unknown }
  export decision of review

  -- anonymous contributions only: no summary at all
  rule anon: list[string] = []
  contribute anon { yield "x" }
  export decision of anon

  -- no contributions at all
  rule bare: boolean = true
  export decision of bare

  -- a later contribution fails after an earlier named check applied
  rule boom: list[string] = []
  contribute boom as ok { yield "a" }
  contribute boom as bad { yield 4 % user.zero }
  export decision of boom

  -- an exported attachment fails after a named check applied
  rule attachfail: boolean = false
  contribute attachfail as grant { yield true }
  export decision of attachfail attach boom as 1 / 0
}
`

func (s *RuntimeTestSuite) namedContributeExec() *executorImpl {
	_, exec := s.mustBuildDeriveExecutor(s.T().Context(), deriveTestProgram{name: "named.sentrie", src: namedContributeSrc})
	return exec
}

func namedUser(overrides map[string]any) map[string]any {
	u := map[string]any{"disabled": false, "admin": false, "is_owner": false, "staff": false, "nul": nil, "zero": 0}
	for k, v := range overrides {
		u[k] = v
	}
	return map[string]any{"user": u}
}

func intp(i int) *int { return &i }

func statep(v trinary.Value) *trinary.Value { return &v }

func (s *RuntimeTestSuite) execNamed(rule string, user map[string]any) *ExecutorOutput {
	out, err := s.namedContributeExec().ExecRule(s.T().Context(), "com/ex", "named", rule, user)
	s.Require().NoError(err)
	return out
}

// contributionsJSON marshals the whole executor output and returns its
// contributions field, or nil when the field is absent.
func (s *RuntimeTestSuite) contributionsJSON(out *ExecutorOutput) json.RawMessage {
	raw, err := json.Marshal(out)
	s.Require().NoError(err)
	var fields map[string]json.RawMessage
	s.Require().NoError(json.Unmarshal(raw, &fields))
	return fields["contributions"]
}

func (s *RuntimeTestSuite) TestNamedContributeReportsEveryOutcome() {
	out := s.execNamed("deny", namedUser(map[string]any{"disabled": true}))
	s.Equal([]any{"base", "same", "anon", "kw"}, box.ToBoundaryAny(out.Decision.Value))
	s.Equal([]ContributionResult{
		{Name: "disabled", Outcome: ContributionApplied, ValueIndex: intp(1)},
		{Name: "suspended", Outcome: ContributionSkippedUndefined},
		{Name: "never", Outcome: ContributionSkippedWhenFalse},
		{Name: "missing_guard", Outcome: ContributionSkippedWhenUnknown},
		{Name: "null_guard", Outcome: ContributionSkippedWhenUnknown},
		{Name: "unknown_guard", Outcome: ContributionSkippedWhenUnknown},
		// the keyword label sits after the anonymous check, which holds index 2
		{Name: "default", Outcome: ContributionApplied, ValueIndex: intp(3)},
	}, out.Contributions)

	// a false guard is told apart from an unknown one, and a true guard applies
	out = s.execNamed("deny", namedUser(map[string]any{"disabled": false, "reason": "late"}))
	s.Equal([]any{"base", "anon", "late", "kw"}, box.ToBoundaryAny(out.Decision.Value))
	s.Equal(ContributionSkippedWhenFalse, out.Contributions[0].Outcome)
	s.Equal(ContributionResult{Name: "suspended", Outcome: ContributionApplied, ValueIndex: intp(2)}, out.Contributions[1])
}

func (s *RuntimeTestSuite) TestNamedContributeBooleanStates() {
	out := s.execNamed("allow", namedUser(map[string]any{"admin": true, "staff": true}))
	s.Equal(trinary.True, out.Decision.State)
	// two simultaneous grants are both reported; a false yield is applied with state false
	s.Equal([]ContributionResult{
		{Name: "admin", Outcome: ContributionApplied, State: statep(trinary.True)},
		{Name: "owner", Outcome: ContributionApplied, State: statep(trinary.False)},
		{Name: "staff", Outcome: ContributionApplied, State: statep(trinary.True)},
	}, out.Contributions)

	out = s.execNamed("allow", namedUser(nil))
	s.Equal(trinary.False, out.Decision.State)
	s.Equal(ContributionSkippedWhenFalse, out.Contributions[0].Outcome)
	s.Nil(out.Contributions[0].State)
	s.Nil(out.Contributions[0].ValueIndex)
}

func (s *RuntimeTestSuite) TestNamedContributeTrinaryUnknownIsApplied() {
	out := s.execNamed("review", namedUser(nil))
	s.Equal([]ContributionResult{
		{Name: "maybe", Outcome: ContributionApplied, State: statep(trinary.Unknown)},
	}, out.Contributions)
}

func (s *RuntimeTestSuite) TestNamedContributeJSONKeepsFalseStateAndZeroIndex() {
	out := s.execNamed("allow", namedUser(map[string]any{"admin": true}))
	s.JSONEq(`[
		{"name":"admin","outcome":"applied","state":"true"},
		{"name":"owner","outcome":"applied","state":"false"},
		{"name":"staff","outcome":"applied","state":"false"}
	]`, string(s.contributionsJSON(out)))

	out = s.execNamed("zero", namedUser(nil))
	s.JSONEq(`[{"name":"only","outcome":"applied","valueIndex":0}]`, string(s.contributionsJSON(out)))

	out = s.execNamed("review", namedUser(nil))
	s.JSONEq(`[{"name":"maybe","outcome":"applied","state":"unknown"}]`, string(s.contributionsJSON(out)))
}

func (s *RuntimeTestSuite) TestNamedContributeOmittedWithoutNamedChecks() {
	for _, rule := range []string{"anon", "bare"} {
		out := s.execNamed(rule, namedUser(nil))
		s.Nil(out.Contributions, rule)
		s.Nil(s.contributionsJSON(out), rule)
	}
}

func (s *RuntimeTestSuite) TestNamedContributeIdentitySurvivesReordering() {
	byName := func(out *ExecutorOutput) map[string]int {
		got := map[string]int{}
		for _, c := range out.Contributions {
			s.Require().Equal(ContributionApplied, c.Outcome)
			s.Require().NotNil(c.ValueIndex)
			got[c.Name] = *c.ValueIndex
		}
		return got
	}

	one := s.execNamed("order1", namedUser(nil))
	s.Equal([]any{"b1", "b2", "dup", "anon", "dup"}, box.ToBoundaryAny(one.Decision.Value))
	s.Equal([]string{"first", "second"}, []string{one.Contributions[0].Name, one.Contributions[1].Name})
	s.Equal(map[string]int{"first": 2, "second": 4}, byName(one))

	two := s.execNamed("order2", namedUser(nil))
	s.Equal([]any{"b1", "b2", "dup", "anon", "dup"}, box.ToBoundaryAny(two.Decision.Value))
	// declaration order follows the source, the names keep their own check
	s.Equal([]string{"second", "first"}, []string{two.Contributions[0].Name, two.Contributions[1].Name})
	s.Equal(map[string]int{"second": 2, "first": 4}, byName(two))

	// the index addresses the element of the final decision value
	for _, out := range []*ExecutorOutput{one, two} {
		vals := box.ToBoundaryAny(out.Decision.Value).([]any)
		for _, c := range out.Contributions {
			s.Equal("dup", vals[*c.ValueIndex], c.Name)
		}
	}
}

func (s *RuntimeTestSuite) TestNamedContributeFailureOmitsSummary() {
	exec := s.namedContributeExec()
	ctx := s.T().Context()

	// a later contribution fails after the earlier named check applied
	out, err := exec.ExecRule(ctx, "com/ex", "named", "boom", namedUser(nil))
	s.Require().Error(err)
	s.Require().NotNil(out)
	s.Nil(out.Contributions)
	s.Nil(s.contributionsJSON(out))

	// an exported attachment fails after the named check applied
	out, err = exec.ExecRule(ctx, "com/ex", "named", "attachfail", namedUser(nil))
	s.Require().ErrorContains(err, "divide by zero")
	s.Require().NotNil(out)
	s.Equal(trinary.Unknown, out.Decision.State)
	s.Nil(out.Contributions)
	s.Nil(s.contributionsJSON(out))

	// ExecPolicy reports the same failed rule without a summary
	outputs, _ := exec.ExecPolicy(ctx, "com/ex", "named", namedUser(nil))
	var seen int
	for _, o := range outputs {
		switch o.RuleName {
		case "boom", "attachfail":
			seen++
			s.Nil(o.Contributions, o.RuleName)
		case "deny":
			s.NotEmpty(o.Contributions)
		}
	}
	s.Equal(2, seen)
}

func (s *RuntimeTestSuite) TestNamedContributeTraceCarriesName() {
	out := s.execNamed("deny", namedUser(map[string]any{"disabled": true}))
	var nodes []*trace.Node
	var walk func(n *trace.Node)
	walk = func(n *trace.Node) {
		if n == nil {
			return
		}
		if n.Op == "rule-contribution" {
			nodes = append(nodes, n)
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(out.RuleNode)

	s.Require().Len(nodes, 8)
	names := make([]any, len(nodes))
	for i, n := range nodes {
		s.Equal(i, n.Meta["index"])
		name, ok := n.Meta["name"]
		if i == 1 {
			// the anonymous check has no name key at all
			s.False(ok)
			continue
		}
		names[i] = name
	}
	s.Equal([]any{"disabled", nil, "suspended", "never", "missing_guard", "null_guard", "unknown_guard", "default"}, names)
	// the existing skip meta is unchanged
	s.Equal("when", nodes[3].Meta["skipped"])
	s.Equal("undefined", nodes[2].Meta["skipped"])
}

const namedImportSrc = `namespace com/ex

policy src {
  fact user: document as user
  rule ok: boolean = user.admin
  export decision of ok
}

policy consumer {
  fact user: document as user
  rule imp = import decision ok from com/ex/src with user as user
  rule allow: boolean = false
  contribute allow as via_import { yield imp }
  export decision of allow
}
`

// An imported decision yielded by a named boolean contribution is applied with
// the decision's own state.
func (s *RuntimeTestSuite) TestNamedContributeImportedDecisionState() {
	_, exec := s.mustBuildDeriveExecutor(s.T().Context(), deriveTestProgram{name: "named_import.sentrie", src: namedImportSrc})
	for name, want := range map[string]trinary.Value{"true": trinary.True, "false": trinary.False} {
		s.Run(name, func() {
			facts := map[string]any{"user": map[string]any{"admin": want == trinary.True}}
			out, err := exec.ExecRule(s.T().Context(), "com/ex", "consumer", "allow", facts)
			s.Require().NoError(err)
			s.Equal(want, out.Decision.State)
			s.Equal([]ContributionResult{{Name: "via_import", Outcome: ContributionApplied, State: statep(want)}}, out.Contributions)
			s.JSONEq(`[{"name":"via_import","outcome":"applied","state":"`+name+`"}]`, string(s.contributionsJSON(out)))
		})
	}
}
