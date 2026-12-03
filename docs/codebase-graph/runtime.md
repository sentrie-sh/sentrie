---
id: runtime
type: System / Package
language: Go
file_path: runtime/
tags: evaluation, execution, sandboxing, javascript, concurrency, back-end
---

# Node: Runtime (Policy Evaluation Engine)

## 1. Architectural Role & Intent
`runtime` is Sentrie's back-end: it takes a validated [[index]] plus a caller-supplied fact map and produces decisions. It owns the tree-walking evaluator, the per-execution scope chain, the embedded JavaScript/TypeScript sandbox used by `use` modules, memoization, cross-policy decision imports, and the trace tree that explains how a decision was reached. This is the only package that executes untrusted-adjacent code and the only one that runs concurrently by design, which makes it the highest-risk area of the system.

## 2. Graph Edges (Strict Relational Data)

| Source (Subject) | Relationship (Predicate) | Target (Object) | Context / Data Payload Flow |
| :--- | :--- | :--- | :--- |
| `runtime` | `LAYERED_ON` | [[index]] | Resolves policies, rules, facts, lets, derives, and export metadata. Requires a validated index. |
| `runtime` | `LAYERED_ON` | [[ast]] | Walks expression nodes directly; there is no separate IR or bytecode. |
| `runtime` | `LAYERED_ON` | [[box]] | `box.Value` is the universal runtime value representation and boundary codec. |
| `runtime` | `LAYERED_ON` | [[trinary]] | Decisions are Kleene three-valued; `Unknown` is the failure-safe default. |
| `runtime` | `LAYERED_ON` | [[builtins]] | Dispatches native builtin calls through the `builtins.Env` interface. |
| `runtime` | `LAYERED_ON` | [[pack]] | Reads `Permissions` to gate module and environment access, and `Location` to resolve module paths. |
| `runtime` | `LAYERED_ON` | [[xerr]] | Structured error sentinels for required facts, recursion, and type failures. |
| `runtime` | `LAYERED_ON` | [[runtime.js]] | Owns the goja VM registry, TypeScript compilation, and the `@sentrie/*` standard library. |
| `runtime` | `LAYERED_ON` | [[runtime.trace]] | Builds the decision explanation tree alongside evaluation. |
| `runtime` | `IMPORTS` | `ext.dop251.goja` | Embedded ECMAScript interpreter for `use` modules. |
| `runtime` | `IMPORTS` | `ext.binaek.perch` | Entry-count-bounded cache for memoized calls. |
| [[cmd]] | `CALLS` | [[runtime]] | The `exec` command builds an executor and runs a policy or rule. |
| [[api]] | `CALLS` | [[runtime]] | Serves evaluation requests against a long-lived executor. |

## 3. Interface Contracts & Public Surface

- **Signature:** `NewExecutor(idx *index.Index, opts ...NewExecutorOption) -> (Executor, error)`
  - **Behavior:** Builds the executor, registers all fourteen Go-backed `@sentrie/*` builtin modules plus the TypeScript `js` shim, and creates the memoization cache. See [[runtime.executor]].
  - **Side Effects:** Creates a `perch` cache bounded by entry count (10,000 memoized calls by default) that allocates entries only when used, and an empty module map.
  - **Exceptions:** **Panics** if `idx.Pack` is nil - it dereferences `idx.Pack.Location` before any nil check.

- **Signature:** `Executor` interface - `ExecPolicy(ctx, namespace, policy, facts) -> ([]*ExecutorOutput, error)`, `ExecRule(ctx, namespace, policy, rule, facts) -> (*ExecutorOutput, error)`, `Index() -> *index.Index`, `Close() -> error`
  - **Behavior:** The public entrypoints. `ExecPolicy` fans out over every exported rule **concurrently** and returns an output per rule even when some fail ([#143](https://github.com/sentrie-sh/sentrie/issues/143)); `ExecRule` runs one. See [[runtime.executor]].
  - **Side Effects:** Executes JavaScript, populates caches, builds trace trees.
  - **Exceptions:** Missing required facts, unexported rules, evaluation errors, recursion errors. From `ExecPolicy`, rule failures arrive together as a `RuleErrors` next to the full outputs; a fact error is a request error, returned alone.

- **Signature:** `ExecutorOutput` - `{ PolicyName, Namespace, RuleName, Decision *Decision, Attachments DecisionAttachments, RuleNode *trace.Node, Contributions []ContributionResult, Error *RuleError }`
  - **Behavior:** The result envelope, JSON-serializable for CLI and API consumers. `Error` (JSON `error`, omitted on success) is set when the rule failed; the decision is then unknown and `Attachments` and `Contributions` are nil, even when the failure came after the value was computed (an attachment that failed), while `RuleNode` keeps the trace: its root carries the error (`withRuleError` sets it unless the node already has a more specific one, and a failing attachment's node is in it), but its `result` and child nodes keep the values computed before the failure, so clients read `decision` and `error`, not the trace. `Contributions` (JSON `contributions`, omitted when empty) is the named-contribution summary of a rule that succeeded ([#340](https://github.com/sentrie-sh/sentrie/issues/340), [[runtime.contribute]]); it is not part of the `import decision` envelope.

- **Signature:** `RuleError` - `{ Title, Status int, Detail }` / `RuleErrors []*RuleError` / `ErrorStatus(err) -> int` (in `runtime/rule_error.go`)
  - **Behavior:** One rule's failure ([#143](https://github.com/sentrie-sh/sentrie/issues/143)), shaped like an RFC 9457 problem document: title `Evaluation Failed`, `Status` from `ErrorStatus` (400 invalid invocation, 503 deadline, 500 otherwise), `Detail` the error message. It unwraps to the underlying error. `RuleErrors` is `ExecPolicy`'s error when any rule failed; its message is the rule messages one per line, in no fixed order, and it unwraps to each. [[api.handle_decision]] uses `ErrorStatus` for its problem documents too.
  - **Side Effects:** N/A.
  - **Exceptions:** N/A.
  - **Side Effects:** N/A.
  - **Exceptions:** N/A.

- **Signature:** `Decision` - `{ State trinary.Value, Value box.Value }` / `DecisionOf(val) -> *Decision`
  - **Behavior:** The decision envelope and its coercion rule. See [[runtime.decision]].
  - **Side Effects:** None.
  - **Exceptions:** None.

- **Signature:** `ExecutionContext` - the per-run scope chain
  - **Behavior:** Holds facts, lets, locals, module bindings, and the recursion stack. See [[runtime.exec_ctx]].
  - **Side Effects:** Mutated throughout evaluation.
  - **Exceptions:** `ErrIllegalFactInjection`.

- **Signature:** `Callable` interface - `Arity() -> int`, `Invoke(ctx, site, args) -> (box.Value, error)`
  - **Behavior:** Unifies lambdas and derives so builtins can accept either. See [[runtime.callable]].
  - **Side Effects:** Evaluation.
  - **Exceptions:** Arity and type-validation failures.

- **Signature:** `CallSite` - implements `builtins.Env`
  - **Behavior:** The frame handed to every builtin, enabling higher-order builtins to call back into evaluation. See [[runtime.builtin_call]].
  - **Side Effects:** N/A.
  - **Exceptions:** N/A.

- **Signature:** Type-ref validation surface - `validateValueAgainstTypeRef` and the per-kind `typeref_*.go` checkers
  - **Behavior:** Enforces declared types and constraints on facts, parameters, and returns at evaluation time.
  - **Side Effects:** None.
  - **Exceptions:** `ErrTypeRef`, `ErrConstraintFailed`, `ErrUnknownConstraint` - see [[runtime.err_typedef]].

## 4. Operational Context & Gotchas
- **Statefulness:** The executor is a **long-lived singleton** holding caches and one loaded module per `use` target; each `ExecRule` creates an **ephemeral** `ExecutionContext` that is discarded afterwards. `Dispose()` exists but is currently a no-op.
- **Performance/Scale Notes:**
  - `ExecPolicy` runs every exported rule in parallel goroutines against a **shared executor**, so all cache and module-loading concurrency issues are exercised on every policy run.
  - Every module call runs in a fresh JS VM ([#105](https://github.com/sentrie-sh/sentrie/issues/105)), at most **10 live VMs per module**; a policy with heavy module use across many concurrent evaluations waits for a slot.
  - Loaded modules are held for the executor's lifetime by canonical module path (no eviction; bounded by the pack's `use` targets), and memoized calls share a 10,000-entry LRU by default - evictions are silent.
- **Dependencies Risk:**
  - **This package converts static guarantees into runtime behaviour.** Everything [[index.validate]] could not prove - type conformance, arity of dynamic callables, module export presence - fails here, at request time, in front of a user.
  - **Concurrency correctness is not fully established.** Attached child contexts share the parent's `modules` map by reference while locking their own mutex, so a bind on a child and a read on the parent would take different locks over the same map. It is latent: modules are bound on the root context before evaluation begins. See [[runtime.exec_ctx]].
  - **Several nil-dereference paths are reachable from policy input**, notably the unchecked `output.RuleNode` in [[runtime.imports]] (facts are bound and validated under one key, the alias, since [#147](https://github.com/sentrie-sh/sentrie/issues/147)).
  - **The JS sandbox is the trust boundary.** Module permissions come from the pack manifest, but once a VM is bound, cache keying decides which export set a policy actually sees - see the canonical-key caveat in [[runtime.executor]].
  - **Failure is biased toward `Unknown`, not toward denial.** A rule that errors yields an `Unknown` decision envelope alongside the error; callers that ignore the error read a permissive-looking result.
