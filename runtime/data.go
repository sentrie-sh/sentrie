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

// loadDefaults gives every declaration with a default its bundled value. A
// default never goes stale: max_age bounds what a source delivers.
//
// The values are shared by every evaluation. Policy code has no operation that
// mutates a value, and a value handed to a TypeScript module is copied at the
// boundary (box.TryToBoundaryAny and normalizeBoundaryForJS).
func (s *DataStore) loadDefaults(ctx context.Context) error {
	pack := s.exec.index.Pack
	loaded := map[*index.Data]*dataVersion{}
	for _, d := range s.exec.index.AllData() {
		file := d.DefaultFile()
		if file == "" {
			continue
		}
		v, ok := pack.DataValues[file]
		if !ok {
			return fmt.Errorf("default %q of data '%s' was not loaded with the pack", file, d.FQN)
		}
		v, err := s.exec.checkDataValue(ctx, d, v)
		if err != nil {
			return fmt.Errorf("default %q of data '%s' does not match its declared type: %w", file, d.FQN, err)
		}
		loaded[d] = &dataVersion{bind: defaultBind, id: pack.DataDigests[file], value: v}
	}
	s.publish(loaded)
	return nil
}

// checkDataValue checks v against d's declared type and binds it to that type.
// Constraint arguments are literals, so no lets or facts are bound for it.
func (e *executorImpl) checkDataValue(ctx context.Context, d *index.Data, v box.Value) (box.Value, error) {
	t := d.Statement.Type
	if t == nil {
		return v, nil
	}
	scope := d.TypeScope()
	ec := NewExecutionContext(scope, e)
	defer ec.Dispose()
	if err := validateValueAgainstTypeRef(ctx, ec, e, scope, v, t, d.Statement.Span()); err != nil {
		return box.Undefined(), err
	}
	return bindTypedValue(v, t), nil
}

// readData returns the version of the declaration that t names under the
// decision's pin, and records the read.
//
// The name resolves where the read is written: in the derive's namespace inside
// a derive body, else in that of ec's policy. That is not the policy being
// evaluated when a lambda came through a decision import.
func readData(ctx context.Context, ec *ExecutionContext, exec *executorImpl, t *ast.DataExpression) (*dataVersion, error) {
	var ns *index.Namespace
	if scope := typeCheckScope(ec, ec.policy); scope != nil {
		ns = scope.Namespace
	}
	d, err := exec.index.LookupData(ns, t.Name)
	if err != nil {
		return nil, err
	}
	recordDataReads(ctx, d)
	pin := exec.data.pinned(ctx)
	if problem := pin.problem(d); problem != "" {
		return nil, fmt.Errorf("%w: data '%s' at %s cannot be read: %s", ErrDataNotReady, d.FQN, t.Span(), problem)
	}
	return pin.versions[d], nil
}

// evalData evaluates `data <name>`. It is allowed in a derive body
// (ec.evalDerive), as in index.walkDeriveExprSeen: the value is the same for
// the whole decision, so the derive stays deterministic.
func evalData(ctx context.Context, ec *ExecutionContext, exec *executorImpl, t *ast.DataExpression) (box.Value, *trace.Node, error) {
	_, n, done := trace.New(ctx, t, "data", map[string]any{"name": t.Name.String()})
	defer done()

	v, err := readData(ctx, ec, exec, t)
	if err != nil {
		return box.Undefined(), n.SetErr(err), err
	}
	return v.value, n.SetResult(v.value), nil
}

// bindLetValue checks val, the value of let v, against v's type and binds it to
// that type. When the let is `let x: T = data name` the result is kept with the
// data's version, so the check runs once per version and not once per decision.
func bindLetValue(ctx context.Context, ec *ExecutionContext, exec *executorImpl, p *index.Policy, v *ast.VarDeclaration, val box.Value) (box.Value, error) {
	scope := typeCheckScope(ec, p)
	key := letType{typ: v.Type, scope: scope}
	var version *dataVersion
	if read, ok := ast.StripComments(v.Value).(*ast.DataExpression); ok {
		var err error
		if version, err = readData(ctx, ec, exec, read); err != nil {
			return box.Undefined(), err
		}
		if bound, ok := version.typed.Load(key); ok {
			return bound.(box.Value), nil
		}
	}
	if err := validateValueAgainstTypeRef(ctx, ec, exec, scope, val, v.Type, v.Value.Span()); err != nil {
		return box.Undefined(), err
	}
	val = bindTypedValue(val, v.Type)
	if version != nil {
		version.typed.Store(key, val)
	}
	return val, nil
}
