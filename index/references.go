// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package index

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/sentrie-sh/sentrie/ast"
	"github.com/sentrie-sh/sentrie/tokens"
)

// Reference is one place in the pack that names a declaration.
type Reference struct {
	// From is the declaration the reference is written in: a *Rule (its export
	// attachments included), *Shape, *Derive, or a policy's
	// *ast.VarDeclaration, *ast.FactStatement or *ast.DataStatement.
	From any
	// Policy is the policy From is declared in, or nil at namespace level.
	Policy *Policy
	// To is the declaration that is named, of the types From may have.
	To any
	At tokens.Range
}

// References returns every reference in the index, in source order. The index
// must have passed Validate. Names resolve as the runtime resolves them, so a
// parameter or block let that hides a declaration is not a reference to it.
// An export names a declaration without using it, and is not included.
func (idx *Index) References(ctx context.Context) ([]Reference, error) {
	var out []Reference
	addShape := func(site typeRefSite, t ast.TypeRef) {
		ref, ok := t.(*ast.ShapeTypeRef)
		if !ok {
			return
		}
		if s, err := idx.LookupShape(site.policy, site.ns, ref.Ref); err == nil && s != nil {
			out = append(out, newReference(site.owner, site.policy, s, ref.Span()))
		}
	}
	if err := idx.forEachTypeRef(ctx, addShape); err != nil {
		return nil, err
	}

	addBase := func(s *Shape) error {
		base, err := idx.ResolveWithBase(s)
		if err == nil && base != nil {
			out = append(out, newReference(s, nil, base, s.Model.WithFQN.Span()))
		}
		return err
	}
	for _, ns := range idx.Namespaces {
		for _, s := range ns.Shapes {
			if err := addBase(s); err != nil {
				return nil, err
			}
		}
		for _, p := range ns.Policies {
			for _, s := range p.Shapes {
				if err := addBase(s); err != nil {
					return nil, err
				}
			}
			// forEachTypeRef leaves out data types, which are checked against
			// the loaded value.
			for _, data := range p.Data {
				forEachNestedTypeRef(data.Type, func(t ast.TypeRef) {
					addShape(typeRefSite{policy: p, ns: ns, owner: data}, t)
				})
			}
		}
	}

	// A callee that is not a plain name is never evaluated: it is a derive's
	// FQN or `alias.function`, so the names in it refer to nothing.
	inCallee := map[ast.Expression]struct{}{}
	err := idx.forEachScopedExpr(ctx, func(k *kindCheckCtx, e ast.Expression) {
		if _, ok := inCallee[e]; ok {
			return
		}
		switch n := e.(type) {
		case *ast.Identifier:
			if to := k.resolveDeclaration(n.Value); to != nil {
				out = append(out, newReference(k.owner, k.policy, to, n.Span()))
			}
		case *ast.CallExpression:
			if _, ok := n.Callee.(*ast.Identifier); ok {
				return
			}
			_ = walkDeriveExprDFS(n.Callee, func(part ast.Expression) error {
				inCallee[part] = struct{}{}
				return nil
			})
			// The runtime reads a/b(x) as a division, not as a derive's FQN.
			fqn := ast.SlashCalleeFQNS(n.Callee)
			if d, ok := idx.DerivesByFQN[fqn]; ok && strings.Count(fqn, ast.FQNSeparator) >= 2 {
				at := n.Callee.Span()
				// The span of a/b/c starts at its last slash.
				first := n.Callee
				for infix, ok := first.(*ast.InfixExpression); ok; infix, ok = first.(*ast.InfixExpression) {
					first = infix.Left
				}
				at.From = first.Span().From
				out = append(out, newReference(k.owner, k.policy, d, at))
			}
		case *ast.ImportClause:
			ns, pol := ImportTarget(k.policy, n)
			if target, err := idx.ResolvePolicy(ns, pol); err == nil {
				if r, ok := target.Rules[n.RuleToImport]; ok {
					out = append(out, newReference(k.owner, k.policy, r, n.Span()))
				}
			}
		}
	})
	if err != nil {
		return nil, err
	}

	slices.SortStableFunc(out, func(a, b Reference) int {
		return cmp.Or(
			cmp.Compare(a.At.File, b.At.File),
			cmp.Compare(a.At.From.Line, b.At.From.Line),
			cmp.Compare(a.At.From.Column, b.At.From.Column),
		)
	})
	// A pipeline that uses its `#` twice holds the piped expression twice.
	return slices.Compact(out), nil
}

// newReference fills in Policy. A shape or derive knows its own, since site is a
// stand-in for one at namespace level; anything else is declared in site.
func newReference(from any, site *Policy, to any, at tokens.Range) Reference {
	policy := site
	switch from := from.(type) {
	case *Shape:
		policy = from.Policy
	case *Derive:
		policy = from.Policy
	}
	return Reference{From: from, Policy: policy, To: to, At: at}
}

// resolveDeclaration returns what an identifier names at the site, or nil for a
// parameter, a block let or a builtin. Outside a derive the order is the
// runtime's evalIdent: parameters, then data and facts, then lets from the
// nearest, then rules, then derives. So a block let does not hide a fact.
func (k *kindCheckCtx) resolveDeclaration(name string) any {
	info, bound := k.scope[name]
	if k.derive == nil {
		if slices.ContainsFunc(k.lambdas, func(lam *ast.LambdaExpression) bool { return slices.Contains(lam.Params, name) }) {
			return nil
		}
		if data, ok := k.policy.Data[name]; ok {
			return data
		}
		if fact, ok := k.policy.Facts[name]; ok {
			return fact
		}
		if bound && info.derive == nil {
			if let, ok := k.policy.Lets[name]; ok && let.Value == info.letInit {
				return let
			}
			return nil
		}
		if r, ok := k.policy.Rules[name]; ok {
			return r
		}
	}
	if info.derive != nil {
		return info.derive
	}
	return nil
}
