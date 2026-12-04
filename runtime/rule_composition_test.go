// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"os"

	"github.com/sentrie-sh/sentrie/trinary"
)

// compositionExec builds an executor from the worked rule-composition fixture,
// so the test runs the same policy text the lang_test harness validates.
func (s *RuntimeTestSuite) compositionExec() *executorImpl {
	src, err := os.ReadFile("../lang_test/0062-rule-composition.sentrie")
	s.Require().NoError(err)
	_, exec := s.mustBuildDeriveExecutor(s.T().Context(), deriveTestProgram{name: "0062.sentrie", src: string(src)})
	return exec
}

func finding(id, reason string) map[string]any {
	return map[string]any{"id": id, "reason": reason}
}

var (
	findDisabled = finding("account_disabled", "Account is disabled")
	findRegion   = finding("region_not_allowed", "Region is not allowed")
)

// TestRuleCompositionDecisionAndFindings pins the decision state, value and
// the exact findings attachment (ids, reasons, order) for each way the worked
// example can go, including the cases that could silently change meaning: an
// admin override that must not hide findings, and absent evidence that must be
// false rather than unknown.
func (s *RuntimeTestSuite) TestRuleCompositionDecisionAndFindings() {
	exec := s.compositionExec()
	ctx := s.T().Context()

	cases := map[string]struct {
		user     map[string]any
		allowed  bool
		findings []any
	}{
		"no findings allows with an empty findings list": {
			user: map[string]any{"disabled": false, "region": "eu", "admin": false}, allowed: true, findings: []any{},
		},
		"two findings at once deny, in the fixed order": {
			user:    map[string]any{"disabled": true, "region": "us", "admin": false},
			allowed: false, findings: []any{findDisabled, findRegion},
		},
		"admin override allows and still attaches both findings": {
			user:    map[string]any{"disabled": true, "region": "us", "admin": true},
			allowed: true, findings: []any{findDisabled, findRegion},
		},
		"absent admin flag grants no override and denies rather than unknown": {
			user:    map[string]any{"disabled": true, "region": "eu"},
			allowed: false, findings: []any{findDisabled},
		},
		"absent admin flag with no findings allows": {
			user: map[string]any{"disabled": false, "region": "eu"}, allowed: true, findings: []any{},
		},
		"non boolean admin flag grants no override": {
			user:    map[string]any{"disabled": true, "region": "eu", "admin": "true"},
			allowed: false, findings: []any{findDisabled},
		},
		"empty user fails closed on region with only that finding": {
			user: map[string]any{}, allowed: false, findings: []any{findRegion},
		},
		"missing disabled adds no finding": {
			user: map[string]any{"region": "eu"}, allowed: true, findings: []any{},
		},
	}
	for name, tc := range cases {
		s.Run(name, func() {
			out, err := exec.ExecRule(ctx, "com/example/access", "checks", "allow", map[string]any{"user": tc.user})
			s.Require().NoError(err)
			s.Require().NotNil(out.Decision)
			want := trinary.False
			if tc.allowed {
				want = trinary.True
			}
			s.Equal(want, out.Decision.State)
			s.Equal(tc.allowed, out.Decision.Value.Any())
			s.Require().Contains(out.Attachments, "findings")
			s.Equal(tc.findings, out.Attachments["findings"].Any())
		})
	}
}

const contributeIdentSrc = `namespace com/ex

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

// TestContributeEvaluatesAsAnOrdinaryIdentifier: the word is a let name, a fact
// alias, a field and an exported rule name, and each evaluates normally.
func (s *RuntimeTestSuite) TestContributeEvaluatesAsAnOrdinaryIdentifier() {
	_, exec := s.mustBuildDeriveExecutor(s.T().Context(), deriveTestProgram{name: "ident.sentrie", src: contributeIdentSrc})
	ctx := s.T().Context()
	facts := map[string]any{"user": map[string]any{"contribute": true}}

	for _, tc := range []struct{ policy, rule string }{
		{"asRule", "viaLet"}, {"asAlias", "viaAlias"}, {"asRule", "contribute"},
	} {
		out, err := exec.ExecRule(ctx, "com/ex", tc.policy, tc.rule, facts)
		s.Require().NoError(err, tc.rule)
		s.Equal(trinary.True, out.Decision.State, tc.rule)
	}
	out, err := exec.ExecRule(ctx, "com/ex", "asRule", "contribute", map[string]any{"user": map[string]any{"contribute": false}})
	s.Require().NoError(err)
	s.Equal(trinary.False, out.Decision.State)
}
