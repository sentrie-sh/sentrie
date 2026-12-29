---
id: runtime.data
type: Module / File
language: Go
file_path: runtime/data.go
tags: pack-data, validation, immutability, derive
---

# Node: runtime.evalData / loadDefaults (Data at Runtime)

## 1. Architectural Role & Intent
Evaluates the `data <name>` expression, loads the bundled defaults into [[runtime.data_store]], and checks values against declared types. Each default is checked once when the executor is built, so a pack whose data does not match fails before any request.

## 2. Graph Edges (Strict Relational Data)

| Source (Subject) | Relationship (Predicate) | Target (Object) | Context / Data Payload Flow |
| :--- | :--- | :--- | :--- |
| `runtime.data` | `READS_FROM` | [[pack]] | `PackFile.DataValues` and `DataDigests`, by `Data.DefaultFile`. |
| `runtime.data` | `CALLS` | [[index.data]] | `AllData` at load, `LookupData` per read. |
| `runtime.data` | `CALLS` | [[runtime.data_store]] | Publishes the defaults; reads the pinned version. |
| `runtime.data` | `CALLS` | [[runtime.typeref]] | `validateValueAgainstTypeRef`, then `bindTypedValue`, in the declaration's own scope. |
| [[runtime.executor]] | `CALLS` | [[runtime.data]] | `NewExecutor` calls `loadDefaults` and fails construction on a mismatch. |
| [[runtime.eval]] | `CALLS` | [[runtime.data]] | Dispatches `ast.DataExpression` to `evalData`. |
| [[runtime.eval_ident]] | `CALLS` | [[runtime.data]] | `bindLetValue` for every typed let. |

## 3. Interface Contracts & Public Surface

- **Signature:** `(*DataStore).loadDefaults(ctx) -> error`
  - **Behavior:** Publishes the checked value of every declaration with a default, with bind `default` and the file's SHA-256 as its version.
  - **Exceptions:** `default "<file>" of data '<fqn>' does not match its declared type: ...`.

- **Signature:** `evalData(ctx, ec, exec, t: *ast.DataExpression) -> (box.Value, *trace.Node, error)`
  - **Behavior:** Resolves the name where the read is written: in the namespace of the context's policy, or of the derive inside a derive body (not of the policy being evaluated, which differs for a lambda that came through a decision import). Returns the pinned value and records the read.
  - **Exceptions:** The lookup errors of [[index.data]]; `ErrDataNotReady`.

- **Signature:** `bindLetValue(ctx, ec, exec, p, v: *ast.VarDeclaration, val) -> (box.Value, error)`
  - **Behavior:** Checks and binds a typed let. For `let x: T = data name` the result is kept with the data version, so the check runs once per version and type.

## 4. Operational Context & Gotchas
- **Dependencies Risk:**
  - **Shared values must never be mutated.** Every concurrent evaluation reads the same boxed value. Values cross into TypeScript only as copies (`box.TryToBoundaryAny`, then `normalizeBoundaryForJS` in [[runtime.modules]]). A future builtin that mutates a list or dict in place would break this.
  - **Reads are explicitly allowed under `evalDerive`,** paired with [[index.derive_purity]], because the pinned value cannot change during a decision.
  - **`NewExecutor` uses `context.Background()`** for the check because it takes no context; the work is CPU-only and bounded by the loader's file size limit.
