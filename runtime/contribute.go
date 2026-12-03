// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"context"
	"slices"

	"github.com/sentrie-sh/sentrie/box"
	"github.com/sentrie-sh/sentrie/index"
	"github.com/sentrie-sh/sentrie/runtime/trace"
	"github.com/sentrie-sh/sentrie/tokens"
	"github.com/sentrie-sh/sentrie/trinary"
)

// ContributionOutcome is what happened to one contribution when its rule was
// evaluated.
type ContributionOutcome string

const (
	// ContributionApplied: the guard was absent or true and the body yielded a
	// value that passed the rule's yield type.
	ContributionApplied ContributionOutcome = "applied"
	// ContributionSkippedWhenFalse: the guard was false.
	ContributionSkippedWhenFalse ContributionOutcome = "skipped_when_false"
	// ContributionSkippedWhenUnknown: the guard was unknown, undefined or null.
	ContributionSkippedWhenUnknown ContributionOutcome = "skipped_when_unknown"
	// ContributionSkippedUndefined: the guard was absent or true and the body
	// yielded undefined.
	ContributionSkippedUndefined ContributionOutcome = "skipped_undefined"
)

// ContributionResult is one named contribution's entry in a rule result's
// `contributions` summary. Consumers identify the check by its name with the
// rule's namespace, policy and rule name, so reordering contributions keeps
// the identity.
type ContributionResult struct {
	Name    string              `json:"name"`
	Outcome ContributionOutcome `json:"outcome"`
	// ValueIndex is set for an applied contribution to a list rule: the
	// zero-based position of its value in the final decision value. It is a
	// pointer so position zero survives omitempty.
	ValueIndex *int `json:"valueIndex,omitempty"`
	// State is set for an applied contribution to a boolean or trinary rule:
	// the value it yielded, encoded like the decision's state.
	State *trinary.Value `json:"state,omitempty"`
}

// validateRuleValue checks a value produced by a rule's body or default
// against the rule's declared type. A rule without a type, and a body that
// yields undefined, are not checked. An imported decision is checked as the
// value it reports.
func validateRuleValue(ctx context.Context, ec *ExecutionContext, e *executorImpl, p *index.Policy, r *index.Rule, val box.Value, at tokens.Range) error {
	if r.Node.Type == nil {
		return nil
	}
	val = DecisionOf(val).reported().Value
	if val.IsUndefined() {
		return nil
	}
	return validateValueAgainstTypeRef(ctx, ec, e, p, val, r.Node.Type, at)
}

// applyContributions combines the rule's own outcome, base, with its
// contributions, evaluated one after another in declaration order so the
// result never depends on scheduling (#143).
//
// A contribution whose `when` does not hold, or whose body yields undefined,
// is skipped. Every other contribution's value must match the type the rule
// takes (the element type of a list[T] rule, or the boolean type itself).
//
//   - list[T]: the result is the base list followed by each contribution's
//     value. A base that is not a list (undefined, null, or the rule's guard
//     did not hold and it has no default) starts the list empty.
//   - boolean or trinary: the result is the Kleene OR of the base state and
//     each contribution's value. A boolean contribution must be true or
//     false; a skipped base is still unknown.
//
// It also returns the summary of the rule's named contributions, one
// ContributionResult per labelled contribution in declaration order, built
// from the evaluation results rather than the trace. A rule with no named
// contributions has a nil summary.
//
// On any error the decision and summary are nil, so ExecRule reports Unknown
// rather than the base or a partly combined value.
func applyContributions(ctx context.Context, ec *ExecutionContext, e *executorImpl, p *index.Policy, r *index.Rule, base *Decision, rn *trace.Node) (*Decision, []ContributionResult, error) {
	kind, yieldType := index.ContributionKindOf(r.Node.Type)

	var items []box.Value
	state := base.State
	if kind == index.ContributionList {
		if xs, ok := base.Value.ListValue(); ok {
			items = slices.Clone(xs)
		} else {
			items = []box.Value{}
		}
	}

	var summary []ContributionResult
	for i, c := range r.Contributions {
		val, outcome, err := evalContribution(ctx, ec, e, p, i, c, rn)
		if err != nil {
			return nil, nil, err
		}
		result := ContributionResult{Name: c.Name, Outcome: outcome}
		if outcome != ContributionApplied {
			if c.Name != "" {
				summary = append(summary, result)
			}
			continue
		}
		if err := validateValueAgainstTypeRef(ctx, ec, e, p, val, yieldType, c.Body.Span()); err != nil {
			return nil, nil, err
		}
		if kind == index.ContributionList {
			// The base list and earlier applied contributions, named or not,
			// occupy the positions before this one.
			at := len(items)
			result.ValueIndex = &at
			items = append(items, val)
		} else {
			tv, ok := val.TrinaryValue()
			if !ok {
				// An imported decision passes the boolean type check by its state.
				tv, _ = val.DecisionState()
			}
			result.State = &tv
			state = state.Or(tv)
		}
		if c.Name != "" {
			summary = append(summary, result)
		}
	}

	var combined box.Value
	if kind == index.ContributionList {
		combined = box.List(items)
	} else {
		combined = box.Trinary(state)
	}
	// A boolean rule's base and contributions were each checked against
	// boolean, which rejects unknown, so an unknown result means none of them
	// produced a value: the base was skipped (its guard did not hold, or it
	// yielded undefined) and no contribution was true. The rule then reports
	// unknown, as a boolean rule without contributions does when its guard
	// does not hold, rather than failing its own type (#144).
	if kind == index.ContributionBool && state == trinary.Unknown && isBooleanTypeRef(r.Node.Type) {
		return DecisionOf(combined), summary, nil
	}
	// The combined value must satisfy the whole declared type too (list
	// constraints such as a maximum length apply to the combined list).
	if err := validateValueAgainstTypeRef(ctx, ec, e, p, combined, r.Node.Type, r.Span()); err != nil {
		return nil, nil, err
	}
	return DecisionOf(combined), summary, nil
}

// evalContribution evaluates one contribution's guard and body, attaching a
// "rule-contribution" trace node to rn, and reports its outcome: skipped when
// the guard is false or unknown (undefined and null guards are unknown) or the
// body yields undefined, applied otherwise. An applied value is not yet
// checked against the rule's yield type. The outcome is meaningless when err
// is set.
func evalContribution(ctx context.Context, ec *ExecutionContext, e *executorImpl, p *index.Policy, i int, c *index.Contribution, rn *trace.Node) (box.Value, ContributionOutcome, error) {
	meta := map[string]any{"index": i}
	if c.Name != "" {
		meta["name"] = c.Name
	}
	ctx, cn, done := trace.New(ctx, c.Node, "rule-contribution", meta)
	defer done()
	rn.Attach(cn)

	if c.When != nil {
		ctx, wn, done := trace.New(ctx, c.When, "contribution-when", map[string]any{})
		defer done()

		cond, condNode, err := eval(ctx, ec, e, p, c.When)
		wn.Attach(condNode).SetResult(cond).SetErr(err)
		cn.Attach(wn)
		if err != nil {
			cn.SetErr(err)
			return box.Undefined(), "", err
		}
		switch box.TrinaryFrom(cond) {
		case trinary.True:
		case trinary.False:
			meta["skipped"] = "when"
			return box.Undefined(), ContributionSkippedWhenFalse, nil
		default:
			meta["skipped"] = "when"
			return box.Undefined(), ContributionSkippedWhenUnknown, nil
		}
	}

	ctx, bn, done := trace.New(ctx, c.Body, "contribution-body", map[string]any{})
	defer done()

	val, bodyNode, err := eval(ctx, ec, e, p, c.Body)
	bn.Attach(bodyNode).SetResult(val).SetErr(err)
	cn.Attach(bn)
	if err != nil {
		cn.SetErr(err)
		return box.Undefined(), "", err
	}
	if val.IsUndefined() {
		meta["skipped"] = "undefined"
		return val, ContributionSkippedUndefined, nil
	}
	cn.SetResult(val)
	return val, ContributionApplied, nil
}
