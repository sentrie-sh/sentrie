---
id: index.references
type: Function / Endpoint
language: Go
file_path: index/references.go
tags: static-analysis, name-resolution, references, introspection
---

# Node: index.References (Reference Walk)

## 1. Architectural Role & Intent
Lists every place in a validated index that names a declaration, with the declaration it is written in. `sentrie pack describe <fqn>` ([[cmd.pack_describe]]) builds `referenced_by` and a rule's `reads` from it. Nothing in validation or evaluation uses it.

## 2. Graph Edges (Strict Relational Data)

| Source (Subject) | Relationship (Predicate) | Target (Object) | Context / Data Payload Flow |
| :--- | :--- | :--- | :--- |
| `index.references` | `CALLS` | [[index.typeref_walk]] | `forEachTypeRef` supplies every type with its scope and owner; `data` types are visited here, since that walk leaves them out. |
| `index.references` | `CALLS` | [[index.builtin_check]] | `forEachScopedExpr` (`builtin_calls.go`) supplies every expression with its scope and owner. |
| `index.references` | `CALLS` | [[index.is_resolve]] | `LookupShape` resolves a shape name. |
| `index.references` | `CALLS` | [[index.shape]] | `ResolveWithBase` resolves a `with` base. |
| `index.references` | `READS_FROM` | [[index.derive]] | `DerivesByFQN` resolves a call by FQN. |
| `index.references` | `CALLS` | [[index.validate]] | `ImportTarget` names an import's policy. |
| [[cmd.pack_describe]] | `CALLS` | [[index.references]] | Once per described item. |

## 3. Interface Contracts & Public Surface

- **Signature:** `(*Index).References(ctx) -> ([]Reference, error)` / `Reference{From, Policy, To, At}`
  - **Behavior:** Returns references in source order. `From` and `To` are pointers into the index: `*Rule`, `*Shape`, `*Derive`, or a policy's `*ast.VarDeclaration` (policy lets only), `*ast.FactStatement` or `*ast.DataStatement`. An attachment's references are written in its rule. An import is a reference to the imported rule, located at the clause. Exports are not references.
  - **Side Effects:** None.
  - **Exceptions:** `validation cancelled` on context cancellation; an unresolvable `with` base, which a validated index does not have.

## 4. Operational Context & Gotchas
- **Statefulness:** Stateless.
- **Performance/Scale Notes:** One type walk and one expression walk over the whole index.
- **Dependencies Risk:**
  - **Name order must follow the runtime's `evalIdent`** ([[runtime.eval_ident]]). Parameters come first, then data and facts, then lets, rules and derives, so a block let named like a fact does not hide it. `kindCheckCtx.scope` alone would say it does.
  - **Scope is lexical.** The runtime evaluates a let or rule in the context that reads it, so a caller's local can reach into it ([[index.ident_check]]). That is not modelled here.
  - **A new declaration site needs an owner.** `forEachScopedExpr` and `forEachTypeRef` set it; a site added without one is reported with a nil `From`.
