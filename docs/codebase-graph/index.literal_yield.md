---
id: index.literal_yield
type: Function / Endpoint
language: Go
file_path: index/literal_yield.go
tags: static-check, type-validation, fact-default
---

# Node: index.literalYieldMismatch (Static Literal Type Check)

## 1. Architectural Role & Intent
Catches the statically obvious type errors at index time: an expression that is, or is a block that yields, a literal whose kind cannot satisfy a declared type. It backs the fact default check in [[index.policy]], so `fact n?: number default "x"` is an index error that `sentrie validate` reports, rather than a runtime failure. Anything that is not a literal is left to the runtime type check.

## 2. Graph Edges (Strict Relational Data)

| Source (Subject) | Relationship (Predicate) | Target (Object) | Context / Data Payload Flow |
| :--- | :--- | :--- | :--- |
| `index.literal_yield` | `DEPENDS_ON` | [[ast]] | Switches on literal node kinds and on the declared `TypeRef`. |
| [[index.policy]] | `CALLS` | [[index.literal_yield]] | `checkFactDefault` for each fact with a typed default. |

## 3. Interface Contracts & Public Surface

- **Signature:** `literalYieldMismatch(body ast.Expression, want ast.TypeRef) -> (ast.Expression, string, bool)`
  - **Behavior:** Reads `body`, or a block's `Yield`, and classifies it as a string, number, boolean, list, dict or null literal; returns the offending literal and its kind when that kind cannot satisfy `want` (after unwrapping a nullable type). A `record[...]` accepts a list literal, since records are fixed-length lists at runtime. A `null` literal against a nullable type passes.
  - **Side Effects:** None.
  - **Exceptions:** None; the caller wraps the mismatch in an `xerr.ErrIndex` error.

## 4. Operational Context & Gotchas
- **Statefulness:** Stateless.
- **Performance/Scale Notes:** Constant work per call.
- **Dependencies Risk:**
  - **Deliberately partial.** Only literal values are checked; document, shape and other types are never checked here, and element types inside a list or dict literal are not inspected.
