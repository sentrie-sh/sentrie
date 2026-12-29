---
id: index.builtin_kind
type: Module / File
language: Go
file_path: index/builtin_kind.go
tags: type-inference, static-analysis, scoping, shape-traversal
---

# Node: index.KindCheckCtx (Static Kind Inference)

## 1. Architectural Role & Intent
A best-effort static type inferencer: given an expression and a lexical scope, it answers "what `box.ValueKind` will this produce?" - or admits it does not know. It supplies the evidence [[index.builtin_check]] needs to reject bad builtin arguments, and it is deliberately **partial**: every uncertain case returns "unknown", which the checker treats as acceptable, so the analysis never produces a false positive.

## 2. Graph Edges (Strict Relational Data)

| Source (Subject) | Relationship (Predicate) | Target (Object) | Context / Data Payload Flow |
| :--- | :--- | :--- | :--- |
| `index.builtin_kind` | `DEPENDS_ON` | [[box]] | `box.ValueKind` is the inference result vocabulary. |
| `index.builtin_kind` | `DEPENDS_ON` | [[ast]] | Maps every `ast.TypeRef` implementation to a kind and uses `ast.RequiredLambdaArity`. |
| `index.builtin_kind` | `DEPENDS_ON` | [[builtins]] | Reads `builtins.Table` for callee identification and `Sig.Result.Kinds` to infer a call's kind. |
| `index.builtin_kind` | `READS_FROM` | [[index.policy]] | Seeds the rule scope from `Facts`, `Data` (with the loaded value's kind via `bindingFromData`), `Lets`, `Derives`, and the namespace's derives. |
| `index.builtin_kind` | `READS_FROM` | [[index.derive]] | Seeds the derive scope from lambda params and the `DefineShort` snapshot. |
| `index.builtin_kind` | `READS_FROM` | [[index.shape]] | Hops through `Model.Fields` to type field-access chains. |
| `index.builtin_kind` | `CALLS` | [[index.shape]] | `lookupShapeFieldTypeReadOnly` takes a `with` parent from `ResolveWithBase`, the resolution hydration uses. |
| [[index.builtin_check]] | `CALLS` | [[index.builtin_kind]] | Resolves argument kinds. |
| [[index.references]] | `CALLS` | [[index.builtin_kind]] | `resolveDeclaration` reads the scope, `lambdas` and `owner`. |

## 3. Interface Contracts & Public Surface

- **Signature:** `kindCheckCtx` - `{ idx, policy, derive, scope map[string]bindingInfo, lambdas, owner }` / `bindingInfo` - `{ kindKnown, kind, typeRef, lambda, derive, letInit }`
  - **Behavior:** `bindingInfo` records everything known about a name: a resolved kind, a type annotation, a lambda or derive body for arity checks, or a let initializer to infer from lazily. `lambdas` are the enclosing lambdas, whose parameters a block let does not hide at runtime, and `owner` is the declaration the expression is written in; only [[index.references]] reads them.
  - **Side Effects:** N/A.
  - **Exceptions:** N/A.

- **Signature:** `newRuleKindCheckCtx(idx, policy) -> *kindCheckCtx` / `newDeriveKindCheckCtx(idx, d) -> *kindCheckCtx`
  - **Behavior:** The rule variant binds facts **by alias** and lets, then policy derives and then namespace derives **only where the name is not already taken** - so a fact or let shadows a derive of the same name, and a policy derive a namespace one, as at runtime. The derive variant binds typed lambda params, then the derive's `DefineShort` visibility snapshot where a parameter does not already hold the name, and resolves their shapes (and the body's) in `d.ShapeScope()`: the derive's own policy, or for a namespace-level derive a `Policy` holding only its namespace, so a namespace derive's shape-typed parameter has a known kind ([#283](https://github.com/sentrie-sh/sentrie/issues/283)). The derive ctx's `policy` is therefore never nil; nothing in a derive body reads its rules, facts or lets (`lookupDerive` and `namesValue` check `derive` first).
  - **Side Effects:** None.
  - **Exceptions:** None.

- **Signature:** `(*kindCheckCtx).bindLet(vd)` / `pushLambdaScope(lam) -> *kindCheckCtx` / `cloneBindingScope(scope)`
  - **Behavior:** Scope extension. `pushLambdaScope` returns a **copy** of the context with a cloned scope and `lam` added to `lambdas`, so sibling branches never see each other's bindings.
  - **Side Effects:** `bindLet` mutates the receiver's scope, which is why callers clone first.
  - **Exceptions:** None.

- **Signature:** `(*kindCheckCtx).localCallee(name) -> (bindingInfo, isRule bool, ok bool)`
  - **Behavior:** Whether an identifier callee resolves to a value binding: a fact, let or parameter in scope (a scope entry that is a derive does not count), or outside a derive body a rule of the policy. Mirrors `calleeIsBinding` in [[runtime.eval_call]].
  - **Side Effects:** None.
  - **Exceptions:** None.

- **Signature:** `(*kindCheckCtx).isBuiltinCall(c) -> (*builtins.Decl, bool)`
  - **Behavior:** Only identifier callees qualify. Applies the precedence **value binding > derive > builtin**, matching the runtime's `getTarget` ([#161](https://github.com/sentrie-sh/sentrie/issues/161)), so a let, parameter, fact or rule named like a builtin is not treated as that builtin. It is the single resolver behind `forEachBuiltinCall`, so builtin arity checks, nondeterminism warnings and capability checks all follow it.
  - **Side Effects:** None.
  - **Exceptions:** None.

- **Signature:** `typeRefKind(idx, policy, ref) -> (box.ValueKind, bool)`
  - **Behavior:** Maps each type-ref implementation to a kind. Documented special cases: `ShapeTypeRef` delegates to `lookupShapeKind` (alias versus complex record); `NullableTypeRef` is **deliberately unknown** because runtime prechecks pass null through; `AnyTypeRef` and `UnionTypeRef` are unknown because they admit more than one kind; `RecordTypeRef` and `SetTypeRef` map to `ValueList` (a set is a tagged list, #162); a `trinary` `TrinaryTypeRef` maps to `ValueTrinary`, which here means "bool or unknown" because at runtime a known truth value is a `ValueBool` ([#135](https://github.com/sentrie-sh/sentrie/issues/135)); a `boolean` one maps to `ValueBool`, since `boolean` rejects unknown (#144).
  - **Side Effects:** None.
  - **Exceptions:** None; unknown is a return value, not an error.

- **Signature:** `resolveShapeReadOnly` / `lookupShapeFieldTypeReadOnly` / `fieldTypeRefHop`
  - **Behavior:** `resolveShapeReadOnly` delegates to `(*Index).LookupShape` ([[index.is_resolve]]), keyed on the whole reference exactly as the runtime does, and treats a lookup error (missing or unexported shape) as unknown. Shape lookup and field traversal that **never mutate** - the `ReadOnly` suffix marks that these must not trigger hydration, since kind checking runs before [[index.commit]]. `lookupShapeFieldTypeReadOnly` and `fieldTypeRefHop` return the field's type **with the scope it resolves in** (the declaring shape's `ShapeScope`, [[index.shape]]), and `resolveFieldAccessChain` and `lookupShapeKind`'s alias recursion use that scope, not the policy the access is written in, matching the runtime ([#281](https://github.com/sentrie-sh/sentrie/issues/281)). A `with` parent comes from `ResolveWithBase` ([[index.shape]]), the resolution hydration and the cycle check use, with a resolver error treated as unknown; the parent's fields then resolve in the child shape's scope.
  - **Side Effects:** None by contract.
  - **Exceptions:** None.

- **Signature:** `(*kindCheckCtx).resolveKind(expr) -> (box.ValueKind, bool)` / `resolveKindGuarded(expr, seen)`
  - **Behavior:** Literals map directly (integer and float both to `ValueNumber`; `true`/`false` to `ValueBool` and `unknown` to `ValueTrinary`, mirroring `box.Trinary`); a lambda is `ValueCallable`; a cast takes its target type; a call takes the builtin's result kind **only when the signature declares exactly one**. `NullLiteral` is explicitly **unknown**, not a null kind. Identifiers recurse through `resolveIdentKindGuarded` with a `seen` set guarding against self-referential lets.
  - **Side Effects:** None.
  - **Exceptions:** None.

- **Signature:** `(*kindCheckCtx).resolveFieldAccessChain(e) -> (box.ValueKind, bool)`
  - **Behavior:** Flattens `a.b.c` into a root plus an ordered field list, then hops the type refs field by field. The root must be an identifier with a **type annotation**; unannotated lets are intentionally unknown.
  - **Side Effects:** None.
  - **Exceptions:** None.

- **Signature:** `(*kindCheckCtx).resolveCallableArity(expr) -> (int, bool)`
  - **Behavior:** Returns the required parameter count for a lambda literal, a bound lambda, or a derive - the input to callback-arity diagnostics.
  - **Side Effects:** None.
  - **Exceptions:** None.

- **Signature:** `kindAllowed(kinds, k) -> bool` / `builtinParamSigAt(sig, i) -> (ParamSig, bool)`
  - **Behavior:** Membership test, except that a static `ValueTrinary` (a `trinary`-typed value, bool or unknown at runtime) is allowed only where both `ValueBool` and `ValueTrinary` are, and a static `ValueDocument` is allowed where `ValueDict` is (a document is always a dict at runtime, so `merge(d, {})` on a `document` fact no longer fails validation); and positional parameter lookup that falls back to the variadic tail once fixed params are exhausted.
  - **Side Effects:** None.
  - **Exceptions:** None.

## 4. Operational Context & Gotchas
- **Statefulness:** Contexts are values; scopes are cloned rather than shared. Safe to fork down a walk.
- **Performance/Scale Notes:** Scope cloning at every block and lambda makes deeply nested bodies quadratic in binding count. `resolveIdentKindGuarded` allocates a fresh `seen` set per let-initializer branch.
- **Dependencies Risk:**
  - **Unknown means "allowed".** Every partial case here directly weakens [[index.builtin_check]]. That trade is deliberate - no false positives - but it means static builtin checking catches far less than its presence suggests.
  - **`typeRefKind`'s switch must list every `ast.TypeRef` implementation**, as its comment states. A new type ref silently infers "unknown" instead of failing, so the gap is invisible until someone notices a missed diagnostic.
  - **Read-only shape access is a hard requirement.** These helpers run **before** commit, when shapes are not yet hydrated, so field lookups can miss inherited fields. Making them trigger hydration would reorder the lifecycle and corrupt the topological guarantee in [[index.commit]].
  - **Integer and float collapse to one kind.** The distinction preserved by the parser is erased here, matching `box`'s single numeric kind - so no arity or kind check can distinguish them.
  - **Two resolutions, on purpose.** A field or alias type goes through `resolveShapeReadOnly` and `LookupShape`, keyed on the reference as written like the runtime's `validateAgainstShapeTypeRef`, so a two-segment or own-namespace qualified type name is unknown to the check, as it is to the runtime. A `with` parent goes through `ResolveWithBase` instead, like hydration. Routing a `with` parent through `LookupShape` skipped inherited fields behind a qualified own-namespace or two-segment base (#308).
  - **Precedence duplication with the runtime.** `localCallee` and `isBuiltinCall` re-implement the runtime's name-resolution order (`calleeIsBinding` and `getTarget`); drift between the two produces checks applied to the wrong callee.
