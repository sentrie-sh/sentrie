// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package index

import (
	"maps"
	"slices"

	"github.com/sentrie-sh/sentrie/ast"
	"github.com/sentrie-sh/sentrie/box"
	"github.com/sentrie-sh/sentrie/builtins"
	"github.com/sentrie-sh/sentrie/trinary"
)

// kindCheckCtx carries lexical scope and policy context for gradual kind resolution.
type kindCheckCtx struct {
	idx    *Index
	policy *Policy
	derive *Derive
	scope  map[string]bindingInfo
	// params are the parameters of every enclosing lambda outside a derive
	// body. A block let of the same name replaces one in scope, but not at
	// runtime.
	params map[string]struct{}
	owner  any // the declaration the expression is written in, see Reference.From
}

type bindingInfo struct {
	kindKnown bool
	kind      box.ValueKind
	typeRef   ast.TypeRef
	lambda    *ast.LambdaExpression
	derive    *Derive
	letInit   ast.Expression
}

func cloneBindingScope(scope map[string]bindingInfo) map[string]bindingInfo {
	out := make(map[string]bindingInfo, len(scope)+1)
	for k, v := range scope {
		out[k] = v
	}
	return out
}

func newRuleKindCheckCtx(idx *Index, policy *Policy) *kindCheckCtx {
	scope := make(map[string]bindingInfo)
	for alias, fact := range policy.Facts {
		scope[alias] = bindingFromFact(idx, policy, fact)
	}
	for alias, data := range policy.Data {
		scope[alias] = bindingFromData(idx, policy, data)
	}
	for name, let := range policy.Lets {
		scope[name] = bindingFromLet(idx, policy, let)
	}
	// A fact or let shadows a derive of the same name, as in the runtime's
	// getTarget and evalIdent, so derives only fill names not yet bound.
	for name, d := range policy.Derives {
		if _, exists := scope[name]; !exists {
			scope[name] = bindingInfo{kindKnown: true, kind: box.ValueCallable, derive: d}
		}
	}
	if policy.Namespace != nil {
		for name, d := range policy.Namespace.Derives {
			if _, exists := scope[name]; !exists {
				scope[name] = bindingInfo{kindKnown: true, kind: box.ValueCallable, derive: d}
			}
		}
	}
	return &kindCheckCtx{idx: idx, policy: policy, scope: scope}
}

func newDeriveKindCheckCtx(idx *Index, d *Derive) *kindCheckCtx {
	scope := make(map[string]bindingInfo)
	// A namespace-level derive has no policy; its shapes resolve in its
	// namespace, through a policy that holds only that namespace.
	policy := d.ShapeScope()
	if d.Lambda != nil {
		for i, p := range d.Lambda.Params {
			info := bindingInfo{}
			if d.Lambda.ParamTypes != nil && i < len(d.Lambda.ParamTypes) && d.Lambda.ParamTypes[i] != nil {
				info.typeRef = d.Lambda.ParamTypes[i]
				if k, ok := typeRefKind(idx, policy, d.Lambda.ParamTypes[i]); ok {
					info.kindKnown = true
					info.kind = k
				}
			}
			scope[p] = info
		}
	}
	if d.DefineShort != nil {
		// A parameter shadows a derive of the same name (runtime getTarget).
		for name, derive := range d.DefineShort {
			if _, exists := scope[name]; !exists {
				scope[name] = bindingInfo{kindKnown: true, kind: box.ValueCallable, derive: derive}
			}
		}
	}
	return &kindCheckCtx{idx: idx, policy: policy, derive: d, scope: scope}
}

func bindingFromFact(idx *Index, policy *Policy, fact *ast.FactStatement) bindingInfo {
	info := bindingInfo{typeRef: fact.Type}
	if fact.Type != nil {
		if k, ok := typeRefKind(idx, policy, fact.Type); ok {
			info.kindKnown = true
			info.kind = k
		}
	}
	return info
}

// bindingFromData binds a `data` declaration. The loaded value is the value
// every evaluation reads, so its kind is known exactly; without a loaded value
// (an index built without a pack) the declared type is used, if any.
func bindingFromData(idx *Index, policy *Policy, data *ast.DataStatement) bindingInfo {
	info := bindingInfo{typeRef: data.Type}
	if idx != nil && idx.Pack != nil {
		if v, ok := idx.Pack.DataValues[data.Name]; ok {
			info.kindKnown = true
			info.kind = v.Kind()
			return info
		}
	}
	if data.Type != nil {
		if k, ok := typeRefKind(idx, policy, data.Type); ok {
			info.kindKnown = true
			info.kind = k
		}
	}
	return info
}

func bindingFromLet(idx *Index, policy *Policy, let *ast.VarDeclaration) bindingInfo {
	info := bindingInfo{letInit: let.Value, typeRef: let.Type}
	if let.Type != nil {
		if k, ok := typeRefKind(idx, policy, let.Type); ok {
			info.kindKnown = true
			info.kind = k
		}
	}
	if lam, ok := let.Value.(*ast.LambdaExpression); ok {
		info.lambda = lam
		info.kindKnown = true
		info.kind = box.ValueCallable
	}
	return info
}

func (k *kindCheckCtx) bindLet(vd *ast.VarDeclaration) {
	info := bindingFromLet(k.idx, k.policy, vd)
	if !info.kindKnown && vd.Value != nil {
		if kind, ok := k.resolveKind(vd.Value); ok {
			info.kindKnown = true
			info.kind = kind
		}
	}
	k.scope[vd.Name] = info
}

func (k *kindCheckCtx) pushLambdaScope(lam *ast.LambdaExpression) *kindCheckCtx {
	scope := cloneBindingScope(k.scope)
	for i, p := range lam.Params {
		info := bindingInfo{}
		if lam.ParamTypes != nil && i < len(lam.ParamTypes) && lam.ParamTypes[i] != nil {
			info.typeRef = lam.ParamTypes[i]
			if kind, ok := typeRefKind(k.idx, k.policy, lam.ParamTypes[i]); ok {
				info.kindKnown = true
				info.kind = kind
			}
		}
		scope[p] = info
	}
	child := *k
	child.scope = scope
	child.params = maps.Clone(k.params)
	if child.params == nil {
		child.params = make(map[string]struct{}, len(lam.Params))
	}
	for _, p := range lam.Params {
		child.params[p] = struct{}{}
	}
	return &child
}

func (k *kindCheckCtx) lookupDerive(name string) *Derive {
	if k.derive != nil {
		if d, ok := k.derive.DefineShort[name]; ok {
			return d
		}
		return nil
	}
	if k.policy == nil {
		return nil
	}
	if d, ok := k.policy.Derives[name]; ok {
		return d
	}
	if k.policy.Namespace != nil {
		if d, ok := k.policy.Namespace.Derives[name]; ok {
			return d
		}
	}
	return nil
}

func (k *kindCheckCtx) isShadowed(name string) bool {
	_, ok := k.scope[name]
	return ok
}

// localCallee reports whether an identifier callee resolves to a value
// binding rather than a derive or builtin, mirroring calleeIsBinding in the
// runtime's getTarget: a fact, let or parameter in scope, or outside a derive
// body a rule of the policy. isRule is set for a rule. A scope entry that is a
// derive is not a value binding.
func (k *kindCheckCtx) localCallee(name string) (info bindingInfo, isRule bool, ok bool) {
	if info, ok := k.scope[name]; ok && info.derive == nil {
		return info, false, true
	}
	if k.derive == nil && k.policy != nil {
		if _, ok := k.policy.Rules[name]; ok {
			return bindingInfo{}, true, true
		}
	}
	return bindingInfo{}, false, false
}

// isBuiltinCall reports the builtin an identifier callee dispatches to. The
// precedence matches the runtime's getTarget: a value binding (localCallee),
// then a visible derive, then a builtin. So a let or parameter named like a
// builtin shadows it in a call as it does in a reference (#161).
func (k *kindCheckCtx) isBuiltinCall(c *ast.CallExpression) (*builtins.Decl, bool) {
	id, ok := c.Callee.(*ast.Identifier)
	if !ok {
		return nil, false
	}
	name := id.Value
	if _, _, ok := k.localCallee(name); ok {
		return nil, false
	}
	if k.isShadowed(name) || k.lookupDerive(name) != nil {
		return nil, false
	}
	decl, ok := builtins.Table[name]
	return decl, ok
}

// typeRefKind maps a static TypeRef to a runtime ValueKind when certain.
// The switch must list every ast.TypeRef implementation; the parser rejects unknown refs.
// ShapeTypeRef delegates to lookupShapeKind (alias vs complex). NullableTypeRef is
// unknown in v1 because runtime Precheck passes null through; AnyTypeRef and
// UnionTypeRef admit more than one kind, so they are unknown too.
// RecordTypeRef maps to ValueList (runtime requires ListValue). A trinary TrinaryTypeRef maps
// to ValueTrinary, which here stands for "boolean or unknown": at runtime a known truth value
// is a ValueBool and only unknown is a ValueTrinary, so kindAllowed admits it only where
// both kinds are allowed. A boolean TrinaryTypeRef rejects unknown, so it maps to ValueBool.
func typeRefKind(idx *Index, policy *Policy, ref ast.TypeRef) (box.ValueKind, bool) {
	if ref == nil {
		return 0, false
	}
	switch tr := ref.(type) {
	case *ast.StringTypeRef:
		return box.ValueString, true
	case *ast.NumberTypeRef:
		return box.ValueNumber, true
	case *ast.TrinaryTypeRef:
		if tr.Boolean {
			// boolean rejects unknown, so a boolean value is always a ValueBool (#144)
			return box.ValueBool, true
		}
		return box.ValueTrinary, true
	case *ast.ListTypeRef, *ast.SetTypeRef:
		return box.ValueList, true
	case *ast.DictTypeRef:
		return box.ValueDict, true
	case *ast.DocumentTypeRef:
		return box.ValueDocument, true
	case *ast.NullableTypeRef, *ast.AnyTypeRef, *ast.UnionTypeRef:
		return 0, false
	case *ast.RecordTypeRef:
		return box.ValueList, true
	case *ast.ShapeTypeRef:
		return lookupShapeKind(idx, policy, tr)
	}
	// Unreachable for parser-produced TypeRefs; satisfies the compiler for the interface switch.
	return 0, false
}

// lookupShapeKind resolves a shape FQN to a ValueKind. Alias shapes recurse through
// AliasOf; complex shapes (Model with fields) are ValueDict.
func lookupShapeKind(idx *Index, policy *Policy, tr *ast.ShapeTypeRef) (box.ValueKind, bool) {
	if tr == nil || tr.Ref == nil {
		return 0, false
	}
	shape := resolveShapeReadOnly(idx, policy, tr.Ref)
	if shape == nil {
		return 0, false
	}
	if shape.AliasOf != nil {
		return typeRefKind(idx, shapeScopeOr(shape, policy), shape.AliasOf)
	}
	if shape.Model != nil && (len(shape.Model.Fields) > 0 || shape.Model.WithFQN != nil) {
		return box.ValueDict, true
	}
	return 0, false
}

// resolveShapeReadOnly resolves ref the way the runtime does (LookupShape keys
// on the whole reference), treating a lookup error as an unknown shape.
func resolveShapeReadOnly(idx *Index, policy *Policy, ref *ast.FQN) *Shape {
	var ns *Namespace
	if policy != nil {
		ns = policy.Namespace
	}
	shape, err := idx.LookupShape(policy, ns, ref)
	if err != nil {
		return nil
	}
	return shape
}

// shapeScopeOr is the scope the shape's own alias and field types resolve in
// (Shape.ShapeScope), or fallback for a hand-built shape that has none.
func shapeScopeOr(shape *Shape, fallback *Policy) *Policy {
	if scope := shape.ShapeScope(); scope != nil {
		return scope
	}
	return fallback
}

// lookupShapeFieldTypeReadOnly returns the field's type and the scope that
// type resolves in: the shape that declares the field, not the policy the
// access is written in (#281). A `with` parent resolves in the child's scope.
func lookupShapeFieldTypeReadOnly(idx *Index, policy *Policy, shape *Shape, fieldName string) (ast.TypeRef, *Policy, bool) {
	if shape == nil {
		return nil, nil, false
	}
	scope := shapeScopeOr(shape, policy)
	if shape.Model != nil {
		if f, ok := shape.Model.Fields[fieldName]; ok {
			return f.TypeRef, f.TypeScope(scope), true
		}
		if shape.Model.WithFQN != nil {
			// The same with-base resolution hydration uses, so the check
			// and the runtime inherit from the same parent (#308). It only
			// reads the index, so it is safe before commit.
			parent, err := idx.ResolveWithBase(shape)
			if err == nil && parent != nil {
				return lookupShapeFieldTypeReadOnly(idx, scope, parent, fieldName)
			}
		}
	}
	return nil, nil, false
}

// fieldTypeRefHop returns the type of field on a value of type ref, with the
// scope that type resolves in, when ref names a shape visible from policy.
func fieldTypeRefHop(idx *Index, policy *Policy, ref ast.TypeRef, field string) (ast.TypeRef, *Policy, bool) {
	if ref == nil {
		return nil, nil, false
	}
	switch tr := ref.(type) {
	case *ast.DocumentTypeRef:
		return nil, nil, false
	case *ast.ShapeTypeRef:
		shape := resolveShapeReadOnly(idx, policy, tr.Ref)
		if shape == nil {
			return nil, nil, false
		}
		return lookupShapeFieldTypeReadOnly(idx, policy, shape, field)
	default:
		return nil, nil, false
	}
}

func (k *kindCheckCtx) resolveKind(expr ast.Expression) (box.ValueKind, bool) {
	return k.resolveKindGuarded(expr, nil)
}

func (k *kindCheckCtx) resolveKindGuarded(expr ast.Expression, seen map[string]struct{}) (box.ValueKind, bool) {
	if expr == nil {
		return 0, false
	}

	switch n := expr.(type) {
	case *ast.StringLiteral:
		return box.ValueString, true
	case *ast.IntegerLiteral, *ast.FloatLiteral:
		return box.ValueNumber, true
	case *ast.ListLiteral:
		return box.ValueList, true
	case *ast.MapLiteral:
		return box.ValueDict, true
	case *ast.TrinaryLiteral:
		// Mirrors box.Trinary: true and false box as ValueBool, unknown as ValueTrinary.
		if n.Value == trinary.Unknown {
			return box.ValueTrinary, true
		}
		return box.ValueBool, true
	case *ast.NullLiteral:
		return 0, false
	case *ast.LambdaExpression:
		return box.ValueCallable, true
	case *ast.CastExpression:
		return typeRefKind(k.idx, k.policy, n.TargetType)
	case *ast.Identifier:
		return k.resolveIdentKindGuarded(n, seen)
	case *ast.FieldAccessExpression:
		return k.resolveFieldAccessChain(n)
	case *ast.CallExpression:
		if decl, ok := k.isBuiltinCall(n); ok {
			kinds := decl.Sig.Result.Kinds
			if len(kinds) == 1 {
				return kinds[0], true
			}
		}
		return 0, false
	default:
		return 0, false
	}
}

func (k *kindCheckCtx) resolveIdentKind(id *ast.Identifier) (box.ValueKind, bool) {
	return k.resolveIdentKindGuarded(id, nil)
}

func (k *kindCheckCtx) resolveIdentKindGuarded(id *ast.Identifier, seen map[string]struct{}) (box.ValueKind, bool) {
	if seen != nil {
		if _, loop := seen[id.Value]; loop {
			return 0, false
		}
	}
	if info, ok := k.scope[id.Value]; ok {
		if info.kindKnown {
			return info.kind, true
		}
		if info.derive != nil {
			return box.ValueCallable, true
		}
		if info.lambda != nil {
			return box.ValueCallable, true
		}
		if info.typeRef != nil {
			return typeRefKind(k.idx, k.policy, info.typeRef)
		}
		if info.letInit != nil {
			branch := make(map[string]struct{}, len(seen)+1)
			for name := range seen {
				branch[name] = struct{}{}
			}
			branch[id.Value] = struct{}{}
			return k.resolveKindGuarded(info.letInit, branch)
		}
	}
	if d := k.lookupDerive(id.Value); d != nil {
		return box.ValueCallable, true
	}
	return 0, false
}

func (k *kindCheckCtx) resolveFieldAccessChain(e *ast.FieldAccessExpression) (box.ValueKind, bool) {
	fields := make([]string, 0, 4)
	cur := ast.Expression(e)
	for {
		fa, ok := cur.(*ast.FieldAccessExpression)
		if !ok {
			break
		}
		fields = append([]string{fa.Field}, fields...)
		cur = fa.Left
	}

	rootTypeRef, ok := k.resolveFieldChainRootTypeRef(cur)
	if !ok {
		return 0, false
	}

	// Each hop's type resolves in the scope of the shape that declares it.
	currentRef, currentScope := rootTypeRef, k.policy
	for _, field := range fields {
		nextRef, nextScope, ok := fieldTypeRefHop(k.idx, currentScope, currentRef, field)
		if !ok {
			return 0, false
		}
		currentRef, currentScope = nextRef, nextScope
	}
	return typeRefKind(k.idx, currentScope, currentRef)
}

func (k *kindCheckCtx) resolveFieldChainRootTypeRef(root ast.Expression) (ast.TypeRef, bool) {
	id, ok := root.(*ast.Identifier)
	if !ok {
		return nil, false
	}
	info, ok := k.scope[id.Value]
	if !ok {
		return nil, false
	}
	// v1: only annotated roots (fact/let/param TypeRef). Unannotated lets whose
	// initializer resolves to a shape are intentionally unknown here - safe, no false positive.
	if info.typeRef != nil {
		return info.typeRef, true
	}
	return nil, false
}

func (k *kindCheckCtx) resolveCallableArity(expr ast.Expression) (int, bool) {
	if expr == nil {
		return 0, false
	}
	switch n := expr.(type) {
	case *ast.LambdaExpression:
		return ast.RequiredLambdaArity(n), true
	case *ast.Identifier:
		if info, ok := k.scope[n.Value]; ok {
			if info.lambda != nil {
				return ast.RequiredLambdaArity(info.lambda), true
			}
			if info.derive != nil && info.derive.Lambda != nil {
				return ast.RequiredLambdaArity(info.derive.Lambda), true
			}
		}
		if d := k.lookupDerive(n.Value); d != nil && d.Lambda != nil {
			return ast.RequiredLambdaArity(d.Lambda), true
		}
	}
	return 0, false
}

func kindAllowed(kinds []box.ValueKind, k box.ValueKind) bool {
	if k == box.ValueDocument {
		// A document is always a dict at runtime (runtime/typeref_document.go).
		return slices.Contains(kinds, box.ValueDict)
	}
	if k == box.ValueTrinary {
		// A trinary-typed value may be either kind at runtime (see typeRefKind).
		return slices.Contains(kinds, box.ValueBool) && slices.Contains(kinds, box.ValueTrinary)
	}
	return slices.Contains(kinds, k)
}

func builtinParamSigAt(sig builtins.Sig, i int) (builtins.ParamSig, bool) {
	if i < len(sig.Params) {
		return sig.Params[i], true
	}
	if sig.Variadic != nil {
		return *sig.Variadic, true
	}
	return builtins.ParamSig{}, false
}
