---
id: runtime.data
type: Module / File
language: Go
file_path: runtime/data.go
tags: pack-data, validation, immutability, derive
---

# Node: runtime.loadData / evalData (Data at Runtime)

## 1. Architectural Role & Intent
Gives every data declaration its value when the executor is built, and evaluates the `data <name>` expression. Each default is checked against the declared type once, so a pack whose data does not match fails before any request.

## 2. Graph Edges (Strict Relational Data)

| Source (Subject) | Relationship (Predicate) | Target (Object) | Context / Data Payload Flow |
| :--- | :--- | :--- | :--- |
| `runtime.data` | `READS_FROM` | [[pack]] | `PackFile.DataValues`, by `Data.DefaultFile`. |
| `runtime.data` | `CALLS` | [[index.data]] | `AllData` at load, `LookupData` per read. |
| `runtime.data` | `CALLS` | [[runtime.typeref]] | `validateValueAgainstTypeRef`, then `bindTypedValue`, in the declaration's own scope. |
| [[runtime.executor]] | `CALLS` | [[runtime.data]] | `NewExecutor` calls `loadData` and fails construction on a mismatch. |
| [[runtime.eval]] | `CALLS` | [[runtime.data]] | Dispatches `ast.DataExpression` to `evalData`. |

## 3. Interface Contracts & Public Surface

- **Signature:** `(*executorImpl).loadData(ctx) -> error`
  - **Behavior:** For every declaration with a default, sorted by FQN, validates the value and stores it bound to its type, so a JSON array declared `set[T]` is a set.
  - **Side Effects:** Writes `executorImpl.data`, before the executor is shared.
  - **Exceptions:** `default "<file>" of data '<fqn>' does not match its declared type: ...`.

- **Signature:** `evalData(ctx, ec, exec, p, t: *ast.DataExpression) -> (box.Value, *trace.Node, error)`
  - **Behavior:** Resolves the name where the read is written: in the namespace of the context's policy, or of the derive inside a derive body (not of the policy being evaluated, which differs for a lambda that came through a decision import), and returns the shared value. The trace node is `data` with the name as written.
  - **Exceptions:** The lookup errors of [[index.data]]; `data '<fqn>' has no value` for a declaration with no default.

## 4. Operational Context & Gotchas
- **Statefulness:** The values live on the executor for its lifetime and are read without a lock.
- **Performance/Scale Notes:** Validation is once per declaration per executor. A read is a few map lookups. A type on the `let` that reads the data is checked on every evaluation.
- **Dependencies Risk:**
  - **Shared values must never be mutated.** Every concurrent evaluation reads the same boxed value. Values cross into TypeScript only as copies (`box.TryToBoundaryAny`, then `normalizeBoundaryForJS` in [[runtime.modules]]). A future builtin that mutates a list or dict in place would break this.
  - **Reads are explicitly allowed under `evalDerive`,** paired with [[index.derive_purity]], because the value cannot change during a decision. If values ever change between decisions, the executor-wide call memo ([[runtime.eval_call]]) must key on them: a memoized derive that reads data would otherwise return an old answer.
  - **`NewExecutor` uses `context.Background()`** for the check because it takes no context; the work is CPU-only and bounded by the loader's file size limit.
