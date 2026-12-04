// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"context"

	"github.com/sentrie-sh/sentrie/box"
	"github.com/sentrie-sh/sentrie/index"
	"github.com/sentrie-sh/sentrie/tokens"
)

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
