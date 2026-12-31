// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"context"
	"fmt"

	"github.com/sentrie-sh/sentrie/ast"
	"github.com/sentrie-sh/sentrie/box"
	"github.com/sentrie-sh/sentrie/index"
	"github.com/sentrie-sh/sentrie/runtime/trace"
)

// loadData takes the value of every data declaration from its default file and
// checks it against the declared type. Constraint arguments are literals, so no
// lets or facts are bound for the check.
//
// The values are shared by every evaluation. Policy code has no operation that
// mutates a value, and a value handed to a TypeScript module is copied at the
// boundary (box.TryToBoundaryAny and normalizeBoundaryForJS).
func (e *executorImpl) loadData(ctx context.Context) error {
	e.data = map[*index.Data]box.Value{}
	for _, d := range e.index.AllData() {
		if d.DefaultFile() == "" {
			continue
		}
		v, ok := e.index.Pack.DataValues[d.DefaultFile()]
		if !ok {
			return fmt.Errorf("default %q of data '%s' was not loaded with the pack", d.DefaultFile(), d.FQN)
		}
		if t := d.Statement.Type; t != nil {
			scope := d.TypeScope()
			ec := NewExecutionContext(scope, e)
			err := validateValueAgainstTypeRef(ctx, ec, e, scope, v, t, d.Statement.Span())
			ec.Dispose()
			if err != nil {
				return fmt.Errorf("default %q of data '%s' does not match its declared type: %w", d.DefaultFile(), d.FQN, err)
			}
			v = bindTypedValue(v, t)
		}
		e.data[d] = v
	}
	return nil
}

// evalData evaluates `data <name>`. It is allowed in a derive body
// (ec.evalDerive), as in index.walkDeriveExprSeen: the value is the same for
// the whole decision, so the derive stays deterministic.
//
// The name resolves where the read is written: in the derive's namespace inside
// a derive body, else in that of ec's policy. p is the policy being evaluated,
// which is another one when a lambda came through a decision import.
func evalData(ctx context.Context, ec *ExecutionContext, exec *executorImpl, p *index.Policy, t *ast.DataExpression) (box.Value, *trace.Node, error) {
	_, n, done := trace.New(ctx, t, "data", map[string]any{"name": t.Name.String()})
	defer done()

	var ns *index.Namespace
	if scope := typeCheckScope(ec, ec.policy); scope != nil {
		ns = scope.Namespace
	}
	d, err := exec.index.LookupData(ns, t.Name)
	if err != nil {
		return box.Undefined(), n.SetErr(err), err
	}
	v, ok := exec.data[d]
	if !ok {
		err := fmt.Errorf("data '%s' has no value", d.FQN)
		return box.Undefined(), n.SetErr(err), err
	}
	return v, n.SetResult(v), nil
}
