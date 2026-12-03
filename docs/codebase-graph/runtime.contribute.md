---
id: runtime.contribute
type: Module / File
language: Go
file_path: runtime/contribute.go
tags: rule-evaluation, incremental-rule, determinism, type-validation
---

# Node: runtime/contribute.go (Rule Contributions and Declared Rule Types)

## 1. Architectural Role & Intent
Combines a rule's own outcome with its `contribute` statements ([#160](https://github.com/sentrie-sh/sentrie/issues/160)) and checks rule values against a declared rule type. Contributions are evaluated one after another in declaration order inside the rule's own evaluation, so the combined result never depends on scheduling ([#143](https://github.com/sentrie-sh/sentrie/issues/143)). Because the combination happens inside rule evaluation, every reader of the rule - another rule's reference, an export, an attachment, a cross-policy import - sees the combined value.

## 2. Graph Edges (Strict Relational Data)

| Source (Subject) | Relationship (Predicate) | Target (Object) | Context / Data Payload Flow |
| :--- | :--- | :--- | :--- |
| `runtime.contribute` | `READS_FROM` | [[index.contribute]] | `ContributionKindOf` and each contribution's guard and body. |
| `runtime.contribute` | `CALLS` | [[runtime.eval]] | Evaluates each guard and body. |
| `runtime.contribute` | `CALLS` | [[runtime.typeref]] | `validateValueAgainstTypeRef` for each contributed value, the combined value, and rule body or default values. |
| `runtime.contribute` | `CALLS` | [[runtime.decision]] | Wraps the combined value via `DecisionOf`; unwraps an imported decision with `reported` before validating. |
| `runtime.contribute` | `CALLS` | [[runtime.trace]] | Opens `rule-contribution`, `contribution-when`, and `contribution-body` nodes. |
| [[runtime.executor]] | `CALLS` | [[runtime.contribute]] | `evaluateRuleOutcome` calls `applyContributions` and passes its summary up to `ExecutorOutput.Contributions`; `evaluateRuleBase` calls `validateRuleValue`. |

## 3. Interface Contracts & Public Surface

- **Signature:** `ContributionOutcome` (`applied`, `skipped_when_false`, `skipped_when_unknown`, `skipped_undefined`) / `ContributionResult` - `{ Name, Outcome, ValueIndex *int, State *trinary.Value }`
  - **Behavior:** One entry of `ExecutorOutput.Contributions` ([[runtime]]). JSON keys are `name`, `outcome`, `valueIndex` and `state`; `valueIndex` and `state` are pointers so `0` and `"false"` survive `omitempty`, and `state` encodes like `decision.state` (`"true"`, `"false"`, `"unknown"`). Consumers identify a check by namespace, policy, rule and name, so reordering contributions keeps the identity and renaming makes a new one.
  - **Side Effects:** N/A.
  - **Exceptions:** N/A.

- **Signature:** `validateRuleValue(ctx, ec, e, p, r, val, at) -> error`
  - **Behavior:** Checks a value the rule's body or default produced against `r.Node.Type`. A rule with no declared type, and a value that is undefined (after unwrapping an imported decision to the value it reports), are not checked. A guard that does not hold with no default produces no value and is never checked.
  - **Side Effects:** May evaluate constraint arguments.
  - **Exceptions:** Type-mismatch and constraint errors from [[runtime.typeref]].

- **Signature:** `applyContributions(ctx, ec, e, p, r, base *Decision, rn *trace.Node) -> (*Decision, []ContributionResult, error)`
  - **Behavior:** For a `list[T]` rule the result is the base list followed by each applied contribution's value; a base that is not a list starts the list empty: undefined, a guard that did not hold with no default, and **a `null` base (for a nullable `list[T]?` rule) all become `[]`**, so a contributed nullable list rule never reports `null`. For a `boolean` or `trinary` rule the result is the Kleene OR of the base state and each applied contribution; a `boolean` rule's contributions must yield true or false (#144). Every contribution is evaluated (no short-circuit), each applied value is checked against the yield type, and the combined value is checked against the full declared type, so list constraints apply to the combined list. The one exception is a `boolean` rule whose result is `Unknown`, which only a skipped base with no true contribution produces: it reports `Unknown` unchecked, as a boolean rule without contributions does when its guard does not hold (PROVISIONAL, #144).
  - **Summary:** Also returns one `ContributionResult` per **named** contribution, in declaration order, built from the loop's own results and never from the trace ([#340](https://github.com/sentrie-sh/sentrie/issues/340)). An applied list contribution carries `ValueIndex`, its zero-based position in the final list: the base elements and every earlier applied contribution, named or anonymous, come before it. An applied boolean or trinary contribution carries `State`, the value it yielded (an applied trinary `unknown` included). Skipped entries carry neither. A rule with no named contributions returns a nil summary.
  - **Side Effects:** Trace nodes under `rn`.
  - **Exceptions:** The first guard, body, or type error, returned with a nil decision and a nil summary so `ExecRule` reports `Unknown`, never the base or a partly combined value. `evaluateRuleBase` does the same for a declared-type mismatch on the body or default.

- **Signature:** `evalContribution(ctx, ec, e, p, i, c, rn) -> (box.Value, ContributionOutcome, error)`
  - **Behavior:** Coerces the guard with `box.TrinaryFrom`: `False` is `skipped_when_false`; `Unknown`, which includes an undefined or `null` guard, is `skipped_when_unknown`. A guard that is absent or true evaluates the body: undefined is `skipped_undefined`, anything else `applied` (its type is checked afterwards by `applyContributions`). The `rule-contribution` node's meta records the declaration `index`, `skipped: "when"` for both guard outcomes or `skipped: "undefined"`, and `name` for a labelled contribution. The outcome is empty when an error is returned.
  - **Side Effects:** Trace nodes.
  - **Exceptions:** Guard or body evaluation errors.

## 4. Operational Context & Gotchas
- **Statefulness:** Stateless; all state is in the execution context.
- **Performance/Scale Notes:** One evaluation per contribution per rule evaluation; the rule's result is not memoised beyond what the execution context already caches.
- **Dependencies Risk:**
  - **A boolean rule's skipped base is `Unknown`, not `False`.** Kleene OR keeps `Unknown OR False` as `Unknown`, so a boolean rule that should default to false says so (`rule allow: boolean = false`).
  - **The summary is not in the trace or in an import.** It travels as its own return value through `evaluateRuleOutcome` and `execRule`, so a rule reference ([[runtime.eval_ident]]) and an `import decision` envelope ([[runtime.imports]]) never see it, and a failed rule omits it even when its contributions applied before an attachment or the callable-decision check failed.
  - **An attachment cannot read its own exported rule.** Attachments run while the rule is still on the recursion stack, so `attach n as count(deny)` on `export decision of deny` is reported as self-recursion; this predates contributions.
