# 344-remove-contribute

## Binaek Sarkar (binaek89@gmail.com)

### 2026-12-04 15:50 - Pick up #344
- Goal: remove the `contribute` statement before the first release, keeping typed rules (`rule name: T`) from #266. No deprecation period, compatibility flag, replacement keyword, named-check schema or tracing redesign.
- Decision recorded on #340: a reviewer should be able to read a rule declaration and see every route to its decision; a `contribute` statement elsewhere in the policy breaks that. Named helper rules, explicit composition and structured findings cover the use cases. #340 closed as not planned, #342 and sentrie-sh/website#109 closed unmerged.
- Working from `main` (`86bfb46`) rather than reverting #266, which also added typed rules.
- Footprint on `main`: `ast/contribute.go`, `parser/contribute.go`, `index/contribute.go`, `runtime/contribute.go` and their tests, `cmd/contribute_test.go`, `lang_test/0052-contribute-rules.sentrie` and `0052b-contribute-rule-types.sentrie`, the `contribute` token in `tokens/token_kind.go`, `parser/lookups.go`, `format/format.go`, both grammars, `index/{policy,policy_stmt,rule,self_reference,validate,builtin_calls}.go`, `runtime/executor.go`, and 22 graph nodes.
- Missing-evidence semantics for the worked example, decided up front so the tests can state them: a check that requires positive evidence to pass (the region allowlist) fails closed, so a missing `region` is a `region_not_allowed` finding; a check that denies on a flag (`disabled`) only fires when the flag is `true`, so a missing flag adds no finding. A missing `admin` flag grants no override.
- No open PRs touch this area (#343 is the scratchpad rule); local `main` matches origin.

### 2026-12-04 15:55 - Remove the statement, keep typed rules
- Moved, not deleted: `validateRuleValue` (the body and default check against a rule's declared type) went from `runtime/contribute.go` to the new `runtime/rule_type.go`; `literalYieldMismatch` (still used for fact defaults in `index/policy.go`) went from `index/contribute.go` to the new `index/literal_yield.go`. Committed as a move on its own before the removal so the diff shows nothing changed in them.
- Deleted `isBooleanTypeRef` from `runtime/typeref_trinary.go`: its only caller was the boolean-contribution combine step, and lint would flag it as unused.
- `contribute` is no longer a keyword: the token kind and keyword map entry are gone, so it lexes as an identifier. A leftover statement fails as whatever the parser says for an unexpected identifier at policy level; no special message.
- Typed-rule coverage that only lived in contribution tests was rewritten without `contribute`: the body and default type mismatches (`badbase`, `baddefault`) plus a computed element mismatch and a list constraint in `runtime/rule_type_test.go`; the skipped-guard boolean rule that reports unknown in `runtime/boolean_unknown_test.go`; `TestParseRuleDeclaredType` moved to `parser/rule_type_test.go`; the formatter case is now `rule types` with a typed `default ... when` rule and a typed rule with an `is Foo?` guard.
- `0052b-contribute-rule-types.sentrie` held only contribution cases, so it went with `0052`. `cmd/contribute_test.go` was all contribution cases. The `contribution body` constraint-argument position is gone; the `rule type` position stays.
- Left the two English uses of "contribute" in `cmd/fmt.go` comments: they describe directories contributing files, not the statement.

### 2026-12-04 15:58 - Graph, worked example and gates
- Graph: deleted the three contribution nodes, added `runtime.rule_type` and `index.literal_yield` for the moved helpers, and rewrote every node that mentioned contributions. Validation now runs twelve checks, so the ordinals in `index.validate` were renumbered; `index.derive_cycle` had called itself the fourth check, which was already stale (it was ninth), and is now eighth.
- Worked example is `lang_test/0062-rule-composition.sentrie`. The `lang_test` harness only parses, indexes and validates, so the expected decisions and findings are written in a comment there and the executable assertions are left to the Go tests.
- No `map` builtin exists; `collect` is the mapping builtin, so findings are `collect(filter(checks, ...), ...)` over a fixed-order list literal. `findings` is typed `list[Finding]` with a closed `Finding { id, reason }` shape, which also exercises a typed rule.
- Checks compare with `== true` / `== "eu"` under `default false when ...`: comparing a missing field gives undefined, the guard does not hold, and the rule falls back to `false`. Probed all five cases with a built binary against a scratch pack: `[]`/true, both findings/false, both findings/true with `admin: true`, `[account_disabled]`/false, `[region_not_allowed]`/false for `{}`. A non-boolean `disabled: "yes"` or `admin: "true"` counts as absent.
- Gates: `make build`, `make test`, `make lint` (0 issues) and `make docs-graph` pass; logs in the scratchpad (`impl-*.log`).
