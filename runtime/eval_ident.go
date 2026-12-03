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

func evalIdent(ctx context.Context, ec *ExecutionContext, exec *executorImpl, p *index.Policy, i *ast.Identifier) (box.Value, *trace.Node, error) {
	ctx, n, done := trace.New(ctx, i, "identifier", map[string]any{"name": i.Value})
	defer done()

	// check in the local scope
	if v, ok := ec.GetLocal(i.Value); ok {
		return v, n.SetResult(v), nil
	}

	if ec.evalDerive != nil && p != nil && p.Facts != nil {
		if _, ok := p.Facts[i.Value]; ok {
			err := fmt.Errorf("facts are not available inside a derive (%q)", i.Value)
			return box.Undefined(), n.SetErr(err), err
		}
	}

	// Pack data declared with `data <name>`. Like a fact it is policy-scoped,
	// so a derive body is refused it explicitly (mirroring
	// index.checkDeriveIdentifier) and receives it only as an argument. The
	// static index rejects an alias that clashes with a fact, let or rule.
	if p != nil && p.Data != nil {
		if d, ok := p.Data[i.Value]; ok {
			if ec.evalDerive != nil {
				err := fmt.Errorf("pack data is not available inside a derive (%q); pass it as an argument", i.Value)
				return box.Undefined(), n.SetErr(err), err
			}
			v, err := packDataValue(exec, d)
			if err != nil {
				return box.Undefined(), n.SetErr(err), err
			}
			return v, n.SetResult(v), nil
		}
	}

	// check whether this has been passed in as a FACT
	if v, ok := ec.GetFact(i.Value); ok {
		return v, n.SetResult(v), nil
	}

	// An optional fact the caller omitted, with no default, is never injected. It reads
	// as undefined, the same value a missing field access yields, so 'x is defined' and
	// 'x.y is defined' can guard it. Inside a derive the guard above has already refused
	// every fact name, so this branch is only reachable outside one.
	if ec.evalDerive == nil && p != nil {
		if f, ok := p.Facts[i.Value]; ok && f.Optional {
			v := box.Undefined()
			return v, n.SetResult(v), nil
		}
	}

	// we couldn't find anything yet - look for a let declaration in the ExecutionContext
	if v, ok := ec.GetLet(i.Value); ok {
		// Check for infinite recursion before evaluating the let declaration
		if err := ec.PushRefStack(i.Value); err != nil {
			return box.Undefined(), n.SetErr(err), err
		}
		defer ec.PopRefStack()

		// we found a let declaration - evaluate it and set the local
		val, letEvalNode, err := eval(ctx, ec, exec, p, v.Value)
		n.Attach(letEvalNode)
		if err != nil {
			return box.Undefined(), n.SetErr(err), err
		}

		// check the type of the let declaration; undefined (missing data)
		// passes through as it does for an untyped let (#148)
		if v.Type != nil && !val.IsUndefined() {
			if err := validateValueAgainstTypeRef(ctx, ec, exec, typeCheckScope(ec, p), val, v.Type, v.Value.Span()); err != nil {
				wrappedErr := fmt.Errorf("invalid value for let declaration %s: %w", i, err)
				return box.Undefined(), n.SetErr(wrappedErr), wrappedErr
			}
			val = bindTypedValue(val, v.Type)
		}

		ec.SetLocal(i.Value, val, false)
		return val, n.SetResult(val), nil
	}

	// Derive bodies must not dispatch rules by identifier - that would break the purity
	// contract (non-deterministic rule evaluation). Only rule/policy evaluation may do this.
	if ec.evalDerive == nil {
		if r, found := p.Rules[i.Value]; found {
			decision, _, _, node, err := exec.execRule(ctx, ec, p.Namespace.FQN.String(), p.Name, r.Name)
			n.Attach(node)
			if err != nil {
				return box.Undefined(), n.SetErr(err), err
			}
			ec.SetLocal(i.Value, decision.Value, false)
			return decision.Value, n.SetResult(decision.Value), nil
		}
	}

	// Allow passing derives as higher-order callbacks by identifier (e.g. filter(items, pred)).
	// The derive itself is invoked via invokeDerive at call time, and only its required
	// parameter count is exposed as arity so optional params can be omitted.
	if d := lookupDeriveByIdentifier(ec, p, i.Value); d != nil {
		v := box.Callable(&deriveCallable{derive: d})
		return v, n.SetResult(v), nil
	}

	err := fmt.Errorf("identifier not found: %s", i.Value)
	return box.Undefined(), n.SetErr(err), err
}
