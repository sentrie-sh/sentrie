---
id: runtime.rule_type
type: Function / Endpoint
language: Go
file_path: runtime/rule_type.go
tags: rule-evaluation, type-validation, typed-rule
---

# Node: runtime.validateRuleValue (Declared Rule Type Check)

## 1. Architectural Role & Intent
Checks the value a rule's body or default produced against the rule's declared type (`rule name: T = ...`). A declared rule type is a runtime contract: the index resolves the shape names and constraint arguments it mentions, and this check, called from rule evaluation, is what rejects a value of the wrong kind. Because the check runs inside rule evaluation, every reader of the rule - another rule's reference, an export, an attachment, a cross-policy import - sees either a conforming value or the rule's error.

## 2. Graph Edges (Strict Relational Data)

| Source (Subject) | Relationship (Predicate) | Target (Object) | Context / Data Payload Flow |
| :--- | :--- | :--- | :--- |
| `runtime.rule_type` | `READS_FROM` | [[index.rule]] | Reads the declared type from `Rule.Node.Type`. |
| `runtime.rule_type` | `CALLS` | [[runtime.decision]] | `DecisionOf(val).reported()` unwraps an imported decision to the value it reports. |
| `runtime.rule_type` | `CALLS` | [[runtime.typeref]] | `validateValueAgainstTypeRef` against the declared type. |
| [[runtime.executor]] | `CALLS` | [[runtime.rule_type]] | `evaluateRuleBase` checks the body value and the default value. |

## 3. Interface Contracts & Public Surface

- **Signature:** `validateRuleValue(ctx, ec, e, p, r, val, at) -> error`
  - **Behavior:** Checks a value the rule's body or default produced against `r.Node.Type`. A rule with no declared type, and a value that is undefined (after unwrapping an imported decision to the value it reports), are not checked. A guard that does not hold with no default produces no value and is never checked, so a `boolean` rule in that state reports `Unknown` rather than failing its own type.
  - **Side Effects:** May evaluate constraint arguments.
  - **Exceptions:** Type-mismatch and constraint errors from [[runtime.typeref]]; `evaluateRuleBase` returns them with a nil decision, so `ExecRule` reports `Unknown` for the rule, never the mismatched value.

## 4. Operational Context & Gotchas
- **Statefulness:** Stateless.
- **Performance/Scale Notes:** One type check per rule evaluation, plus any constraint argument evaluation.
- **Dependencies Risk:**
  - **An undefined body is not a type error.** A body that yields undefined stays `Unknown` without being checked, matching an untyped rule.
