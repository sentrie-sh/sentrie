---
id: runtime.executor
type: Class
language: Go
file_path: runtime/executor.go
tags: orchestration, concurrency, fact-binding, module-binding, entrypoint
---

# Node: runtime.Executor (Execution Orchestrator)

## 1. Architectural Role & Intent
The top-level driver: it owns the index, the JS registry, the loaded modules, and the call-memoization cache, and it sequences a full evaluation - resolve the policy, verify the rule is exported, bind facts (injected or defaulted), bind lets, bind `use` modules, validate fact types, evaluate the rule outcome, then compute export attachments. `ExecPolicy` fans this out across every exported rule concurrently, making the executor both the entrypoint and the concurrency boundary of the system.

## 2. Graph Edges (Strict Relational Data)

| Source (Subject) | Relationship (Predicate) | Target (Object) | Context / Data Payload Flow |
| :--- | :--- | :--- | :--- |
| `runtime.executor` | `CALLS` | [[runtime.pack_data]] | `NewExecutor` validates typed pack data declarations once. |
| `runtime.executor` | `DEPENDS_ON` | [[index]] | `ResolvePolicy`, `VerifyRuleExported`, `Policy.Facts/Lets/Uses/Rules/RuleExports`. |
| `runtime.executor` | `CALLS` | [[runtime.exec_ctx]] | Creates the per-run context and injects facts, lets, and module bindings. |
| `runtime.executor` | `CALLS` | [[runtime.eval]] | Evaluates fact defaults, the `when` gate, the body, the `default` clause, and attachments. |
| `runtime.executor` | `CALLS` | [[runtime.decision]] | Wraps the final value via `DecisionOf`. |
| `runtime.executor` | `CALLS` | [[runtime.contribute]] | Validates rule values against a declared type and combines contributions. |
| `runtime.executor` | `CALLS` | [[runtime.modules]] | Loads one `jsModule` per module path and builds a per-`use` `ModuleBinding` over it. |
| `runtime.executor` | `CALLS` | [[runtime.js]] | `NewRegistry`, `RegisterGoBuiltin`, `PrepareUse`, `NewAliasRuntime`, `SetupStdLib`, `Require`. |
| `runtime.executor` | `READS_FROM` | [[capabilities]] | `WithCapabilities` keeps the grant for builtin dispatch and installs it on the JS registry. |
| `runtime.executor` | `MUTATES` | `ext.binaek.perch` | Populates the call-memoization cache. |
| `runtime.executor` | `CALLS` | [[runtime.trace]] | Opens `rule-outcome`, `rule`, `rule-when`, `rule-default`, `rule-body`, and `attachment` nodes. |
| [[runtime.imports]] | `CALLS` | [[runtime.executor]] | Cross-policy decision imports re-enter through `ExecRule`. |
| [[cmd]] | `CALLS` | [[runtime.executor]] | Builds an executor and runs a policy or rule. |
| [[api]] | `CALLS` | [[runtime.executor]] | Reuses one executor across requests. |

## 3. Interface Contracts & Public Surface

- **Signature:** `NewExecutor(idx *index.Index, opts ...NewExecutorOption) -> (Executor, error)`
  - **Behavior:** Constructs the executor, registers fourteen Go builtin modules (`uuid`, `crypto`, `time`, `encoding`, `collection`, `jwt`, `regex`, `net`, `hash`, `url`, `string`, `json`, `semver`, `math`) and the TypeScript `js` shim, creates the memoization cache, applies options, then validates every typed `data <name>: T` declaration against its loaded pack data once ([[runtime.pack_data]]).
  - **Side Effects:** Creates a memoization cache of 10,000 entries; `perch` allocates entries lazily, so construction costs a few kilobytes. The module map starts empty. Evaluates constraint arguments of typed data declarations.
  - **Exceptions:** Returns a non-nil error only when pack data does not match its declared type (`pack data "<name>" in policy <fqn> does not match its declared type`). It **panics** when `idx.Pack` is nil.

- **Signature:** `WithEvalTimeout(d time.Duration) -> NewExecutorOption` / `DefaultEvalTimeout = 10s`
  - **Behavior:** Sets the deadline `ExecRule` and `ExecPolicy` derive from their caller's context ([#142](https://github.com/sentrie-sh/sentrie/issues/142)). When it passes, the running module call is interrupted (`js.InterruptOnDone`), the evaluator stops at its next rule, derive or lambda entry ([#225](https://github.com/sentrie-sh/sentrie/issues/225)), and the evaluation fails with an error wrapping `context.DeadlineExceeded`, prefixed `evaluation exceeded its <d> deadline` when this deadline (not the caller's) ended it. A nested `ExecRule` (cross-policy import) inherits the earlier deadline. `d <= 0` disables it. `exec` and `serve` set it from `--eval-timeout`.
  - **Side Effects:** None.
  - **Exceptions:** None.

- **Signature:** `ContextWithEvalTimeout(ctx context.Context, d time.Duration) -> context.Context`
  - **Behavior:** Carries a per-evaluation deadline that `withEvalDeadline` uses **instead of** the `WithEvalTimeout` value, shorter or longer, and even when that is disabled ([#243](https://github.com/sentrie-sh/sentrie/issues/243)). It replaces the executor's deadline rather than adding a second one, so the error still reads `evaluation exceeded its <d> deadline` with the value used. `d <= 0` is ignored. The executor does not cap it: [[api.handle_decision]] sets it per request from `Sentrie-Timeout` after checking it against `--eval-max-timeout`.
  - **Side Effects:** None.
  - **Exceptions:** None.

- **Signature:** `WithCallMemoizeCacheSize(entries int) -> NewExecutorOption`
  - **Behavior:** Replaces the memoization cache with one bounded at `entries` entries. The default cache it replaces holds nothing yet, so the swap is cheap.
  - **Exceptions:** Panics (inside `perch.New`) when `entries` is <= 0.
  - **Side Effects:** Allocation.
  - **Exceptions:** None.

- **Signature:** `(*executorImpl).Close() -> error`
  - **Behavior:** Drops every loaded module and rejects later module loads with `ErrExecutorClosed`. Modules are collected under `modulesMu` and closed after it is released; `jsModule.close` is a lock-free atomic flag, so a module whose export check is stuck in its own code cannot block Close or other loads. A binding made before Close fails at call time with an error matching `errors.Is(err, ErrExecutorClosed)`. Idempotent. A module call already running keeps its own VM and finishes normally. `exec`, `validate` and `serve` in [[cmd]] call it.
  - **Side Effects:** Clears the module map.
  - **Exceptions:** Always nil today.

- **Signature:** `WithCapabilities(grant *capabilities.Capabilities) -> NewExecutorOption` (in `runtime/capabilities.go`)
  - **Behavior:** Stores the operator's grant ([[capabilities]]) for the builtin gate in [[runtime.eval_call]] and calls `jsRegistry.SetCapabilities`, so `bindUses` and every `require()` are held to it. These are the runtime halves of `index.CheckCapabilities`, which callers run at load time. A nil grant allows everything.
  - **Side Effects:** Mutates the executor and its registry during construction.
  - **Exceptions:** None at construction; denials surface from `ExecRule` wrapping `xerr.ErrNotGranted` (goja's exception wrapping preserves it).

- **Signature:** `CheckModuleGrants(exec Executor) -> error` (in `runtime/capabilities.go`)
  - **Behavior:** Load-time check for TypeScript. For every `use` in the index (sorted), calls `jsRegistry.CheckUseRequires`, which compiles the module and checks each static `require("...")` in pack-local code, transitively, against the grant. Errors are prefixed with the `use` span, alias and policy, and joined. Returns nil without a grant.
  - **Side Effects:** Compiles every used module (cached for the process).
  - **Exceptions:** Grant denials wrapping `xerr.ErrNotGranted`; resolution and compile errors.

- **Signature:** `(*executorImpl).ExecPolicy(ctx, namespace, policy, facts) -> ([]*ExecutorOutput, error)`
  - **Behavior:** Resolves the policy, derives one deadline for the whole policy, and launches one goroutine per exported rule via `wg.Go`, each running `execRuleFrom` with no caller. One failing rule does not fail the others ([#143](https://github.com/sentrie-sh/sentrie/issues/143)): every rule gets an output, and a failing one reports unknown, with no attachments, and its `RuleError` in `Error` (built by `withRuleError` in `runtime/rule_error.go`, which resets the decision and drops the attachments and contributions summary of an output that already exists, as for an attachment that failed after the value was computed, after the policy deadline's `annotate` adds `evaluation exceeded its <d> deadline` to that rule's error when the deadline ended it). Each goroutine builds its own output and takes the mutex once, to append the output and, if it failed, its `RuleError`; the slices are read only after `wg.Wait`. Output order is not fixed (the user declined a total order).
  - **Side Effects:** Full concurrent evaluation; JS execution; cache population.
  - **Exceptions:** A request error, with nil outputs: policy resolution failure, or a fact error of the call (binding in `execRuleFrom`: missing required fact, null, unresolvable default; or a fact failing its declared type in `execRule`). Facts are the policy's, so that error is the same for every rule and is returned once rather than per rule. `asRequestError` (`runtime/rule_error.go`) marks it for a top-level call and its own execution context, and a context error (deadline) is never a request error. For an imported policy's context `asImportedFactError` marks only a fact error caused by the importing policy's `with` (a value failing its type, a null for a fact that does not accept null, or a required fact with no `with`, flagged by `withFactError`): it is an invalid invocation naming the imported policy (`imported policy <ns/policy>: fact 'n': ...`, `imported policy <ns/policy>: required fact not found: n`), and `asRequestError` passes it through, so the whole request fails with a 400 like a caller's fact error ([#147](https://github.com/sentrie-sh/sentrie/issues/147), user decision 11; the user confirmed the same for the missing fact). Any other imported failure (a default failing its type, an evaluation error) stays the importing rule's failure. When several rules hit different request errors (two imports with different bad `with` facts), `firstDeclaredError` returns the one of the rule declared earliest in the policy (by `Policy.Statements`, then rule name), never the first goroutine to finish. A supplied fact failing its type is also wrapped as an invalid invocation (400 on serve, [#147](https://github.com/sentrie-sh/sentrie/issues/147)); a default failing its type stays a 500, the policy's fault. Otherwise, when any rule failed, a `RuleErrors` next to the complete outputs (callers check for it with `errors.As`); a recovered panic is that rule's error, `panic in ExecRule "<rule>": …`.

- **Signature:** `(*executorImpl).BuiltinModules() -> []string`
  - **Behavior:** The sorted keys of every built-in module registered on the executor's registry (`@sentrie/uuid` ... `@sentrie/js`), Go and TypeScript backed. Part of the `Executor` interface so [[api.health]] can report them.
  - **Side Effects:** None.
  - **Exceptions:** None.

- **Signature:** `(*executorImpl).ExecRule(ctx, namespace, policy, rule, injectedFacts) -> (*ExecutorOutput, error)` / `execRuleFrom(..., caller *ExecutionContext)`
  - **Note:** `ExecRule` is `execRuleFrom` with no caller. [[runtime.imports]] passes the importing context, whose call depth and eval frame counter the new root context inherits.
  - **Behavior:** Verifies the rule is exported, creates the context, then for each declared fact: looks up the injected value by the fact's declared **name** and binds it under its **alias** ([#147](https://github.com/sentrie-sh/sentrie/issues/147)), uses it if present, errors if a required fact is missing, or evaluates the declared default. A default that errors or evaluates to `Undefined` (for example one reading an omitted optional fact) is `ErrUnresolvableFact`; an omitted optional fact with no default is left uninjected and reads as `Undefined` (see [[runtime.eval_ident]]). Binds lets, binds `use` modules, and delegates to `execRule`. A rule whose whole (reported) value is a callable is that rule's error ([#141](https://github.com/sentrie-sh/sentrie/issues/141)): the output has no attachments and no contributions summary, the rule node carries the error, and the error wraps `ErrCallableDecision`. This error replaces any attachment error, since `execRule` evaluates attachments after the value and they are dropped. This covers top-level evaluation and `import decision` ([[runtime.imports]]). A callable nested inside the value, or an attachment that is a callable, is not an error and encodes as `{"kind":"callable"}` ([[box.value]]). On error with no decision, substitutes an `Unknown` decision so the envelope is always populated. On success the output carries `execRule`'s contributions summary in `Contributions` (#340). `ExecRule` always returns an output on error, even for a rule that failed before evaluation (unexported, missing fact), with the failure in `Error` as well as the returned error, an unknown decision, no attachments and no contributions summary ([#143](https://github.com/sentrie-sh/sentrie/issues/143)); `execRuleFrom` itself, which [[runtime.imports]] calls, still returns a nil output for those. `execRuleFrom` alone may also return the computed decision and partial attachments next to an attachment error, which `withRuleError` discards. A ctx deadline hit during an attachment of a lambda-valued rule reports `ErrCallableDecision`, not the timeout (fails closed). Reports `decision.reported()`, so a rule whose body is a bare import reports the imported value, not the import envelope (#136).
  - **Side Effects:** Mutates the execution context; executes JavaScript.
  - **Exceptions:** `xerr.ErrRequiredFact`; `fact '%s' cannot be null` (unless `ast.AcceptsNull` holds for the declared type: `T?`, `any`, or a union with such a member); `fact '%s' cannot have null default value`; `xerr.ErrUnresolvableFact`; `ErrCallableDecision` (`rule <ns>/<policy>/<rule>: a rule's value cannot be a callable`); anything from evaluation.

- **Signature:** `(*executorImpl).execRule(ctx, ec, namespace, policy, rule) -> (*Decision, []ContributionResult, DecisionAttachments, *trace.Node, error)`
  - **Behavior:** Returns `ctx.Err()` without evaluating if the context has ended ([#225](https://github.com/sentrie-sh/sentrie/issues/225)), so a rule reached from another rule, a cross-policy import, or one `ExecPolicy` starts late does not begin. Otherwise looks up the rule, pushes it onto the recursion stack, opens the trace node, validates every injected fact against its declared type ref (a failure is a `factError` naming the fact, `fact 'n': ...`, or `default value of fact 'n': ...` for a default), evaluates the outcome, then evaluates each export attachment in declaration order. An attachment that fails is attached to the rule node with its error, and the rule node carries the error too, so the trace shows where the rule failed (#143). The named-contributions summary from `evaluateRuleOutcome` is returned beside the decision, never inside it (the trace boxes the decision, and `Decision.reported()` keeps only state and value), and is nil on any error, including an attachment error after the contributions applied. A callable value is not an error here: an in-policy rule reference ([[runtime.eval_ident]]) goes through `execRule`, so an unreported rule whose value is a lambda works as a helper callback, as in `filter(xs, helper)`.
  - **Side Effects:** Trace tree construction; recursion-stack mutation.
  - **Exceptions:** the context error; `xerr.ErrRuleNotFound`; recursion errors; type-validation failures; attachment evaluation errors.

- **Signature:** `evaluateRuleOutcome(ctx, ec, e, p, r) -> (*Decision, []ContributionResult, *trace.Node, error)`
  - **Behavior:** The rule semantics in one place. `evaluateRuleBase` applies the rule's own clauses: `when` defaults to `True` when absent; if the gate is **not true** the rule yields the `default` expression (or `Unknown` when there is none); otherwise it yields the body. Note the gate uses `IsTrue()`, so both `False` **and** `Unknown` take the default branch. The `default` covers only the gate: a body that yields `undefined` stays `Unknown` and a body error stays the rule's error, and an error raised in the `default` expression is returned as the rule's error rather than dropped to `Unknown` ([#148](https://github.com/sentrie-sh/sentrie/issues/148)). A body or default value is checked against the rule's declared type, if any. When the rule has contributions, `applyContributions` ([[runtime.contribute]]) then combines them with that outcome in declaration order and returns the named-contributions summary; a rule without contributions, or one that failed, returns a nil summary.
  - **Side Effects:** Trace nodes.
  - **Exceptions:** Propagated from the gate, default, body, or a contribution; declared-type mismatches.

- **Signature:** `(*executorImpl).bindUses(ctx, ec, p) -> error` / `getModuleBinding(ctx, use, ms) -> (*ModuleBinding, error)` / `getModule(ctx, ms) -> (*jsModule, error)` / `loadJSInstance(ctx, ms) -> (*JSInstance, error)`
  - **Behavior:** Resolves each `use` to a module spec relative to the policy file's directory and binds it under the policy's alias. `getModule` returns the module keyed by **module path alone**, loading it once per executor lifetime into a plain map (`modules`): the first caller loads (its probe VM), concurrent first callers wait on that load (singleflight), and a failed load is not cached. A waiter whose own context is still live retries when the load failed only on the loader's context; `loadJSInstance` builds a fresh VM, pins the execution-start time before any module code runs, and loads the module through the cached `goja.Program`. It runs once per call (see [[runtime.modules]]). `getModuleBinding` then checks this `use`'s named exports against the module and returns a per-`use` `ModuleBinding` holding the alias and the requested names. The export projection is applied per binding at call time, so two `use`s of one module never see each other's restriction ([#102](https://github.com/sentrie-sh/sentrie/issues/102)).
  - **Side Effects:** Compiles and executes JavaScript on first load of a module; populates the module map.
  - **Exceptions:** Module resolution failures; `module %s missing required export %q` (per `use`, at bind time); module load failures; `ErrExecutorClosed` after `Close`.

## 4. Operational Context & Gotchas
- **Statefulness:** Long-lived and shared. Caches and loaded modules outlive individual executions and are reused across concurrent calls.
- **Performance/Scale Notes:** Every exported rule of a policy runs in parallel against shared caches. Each module call loads a fresh VM, at most 10 live per module, so contention appears as latency, not errors. Binding happens per `ExecRule` but is cheap: a map lookup plus the export check against the probe. A module is loaded once per executor ([#191](https://github.com/sentrie-sh/sentrie/issues/191)).
- **Dependencies Risk:**
  - **Panic recovery in `ExecPolicy` reports the panic as that rule's error** through the same locked append as any other result, naming the rule, so concurrent rule failures are not lost or raced.
  - **`ExecPolicy` output order is nondeterministic, and so is the order of the lines in a `RuleErrors` message.** It ranges over the `RuleExports` map and appends as goroutines finish, so callers must not rely on ordering; match outputs by `RuleName`.
  - **A `RuleErrors` from `ExecPolicy` is not a failed call.** The outputs are complete; a caller that treats any error as fatal (as `bench` does) loses them.
  - **The module map never evicts.** Its size is bounded by the pack's distinct `use` targets, which are fixed once the pack is indexed. An executor that outlives its pack (a reload) must be closed and replaced, not reused.
  - **`defer done()` inside the attachment loop** accumulates trace closures until `execRule` returns rather than closing each span promptly; the same pattern appears in `evaluateRuleOutcome`.
  - **The `when` gate treats `Unknown` as "not true".** A guard that evaluates to `Unknown` silently takes the default branch rather than propagating uncertainty into the body.
  - **What the deadline does and does not bound.** It stops JavaScript wherever module code runs: module loads, export-key capture, the bind-time export check (which also clears any interrupt left on the probe), the export lookup, the call and its return conversion (`runGuardedJS` and `recoverUncaughtJS` in `runtime/modules.go`) and `js.MaxCallStackSize` (10,000 frames) bounds JS recursion. Sentrie's own Go-side evaluation checks the context at rule entry (`execRule`), derive entry ([[runtime.derive_invoke]]) and lambda application ([[runtime.callable]]), so collection operators stop within one element of the deadline even with no module calls ([#225](https://github.com/sentrie-sh/sentrie/issues/225)). Work between two checks, such as one `in` over a large list, is not interrupted. **Memory is not bounded per evaluation**: goja has no heap cap, so operators should set `GOMEMLIMIT` and a container memory limit (README "Evaluation Limits").
  - **`NewExecutor`'s error return covers pack data only.** It fails when typed pack data does not match its declaration; the nil-pack panic is still not an error return.
