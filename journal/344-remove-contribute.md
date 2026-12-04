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

### 2026-12-04 16:01 - Tests and local CI gate
- Added `runtime/rule_composition_test.go`: runs the real `lang_test/0062-rule-composition.sentrie` through `ExecRule` and asserts state, value and the exact `findings` attachment (ids, reasons, order) for eight inputs, including admin override keeping both findings, absent admin, `admin: "true"` (no override), `{}` and a missing `disabled`. Also `TestContributeEvaluatesAsAnOrdinaryIdentifier`.
- Added `parser/contribute_identifier_test.go` (statement rejected with `unexpected token 'Ident'` at the word; identifier uses parse), `cmd/contribute_identifier_test.go` (same through `validate` on a pack), `TestContributeFormatsAsAnOrdinaryIdentifier` in `format/format_test.go`, and `TestTypedRuleRejectsAValueOfTheWrongType` in `runtime/rule_type_test.go` (`value high is not a number` for body and default).
- Typed-rule coverage kept from #266: wrong body, default, element and list constraint (`TestTypedRuleChecksItsValue`), parser type (`parser/rule_type_test.go`), fact default literal mismatch (`index/fact_binding_test.go`). Main never rejected a wrong-kind literal rule body statically (only contributions and fact defaults), so there is no index test for that.
- Bite proofs, run in a throwaway main worktree: `contribute` identifier tests (cmd, runtime, format, parser) fail on main with `expected Ident, got contribute`; the statement-rejected tests fail on main because it parses. Fixture mutations: dropping the override from `allow`, `region_allowed` defaulting to true, swapped finding order and `admin_override` defaulting to unknown each fail the matching cases. Removing the declared types makes `TestTypedRuleRejectsAValueOfTheWrongType` fail.
- Problem found: `tokens/token_kind.go` has a stray blank line before the closing brace of the keyword map, so `gofmt -l` lists it. Not a test file, so left for the implementer.
- Gates: `make test`, `make lint`, `make docs-graph` and the race run over tokens, parser, index, format, ast and cmd pass; no em dash and no AI signature.

### 2026-12-04 16:04 - Address review
- The test agent found a stray blank line before the closing brace of the keyword map in `tokens/token_kind.go`, left by the contribute removal; `gofmt -w` fixed it in 4ccca27.
- PR description: "Changes by area" now uses one `###` subheading per area, and Review notes say the website half of the issue is sentrie-sh/website#110, targeting `next` and merging after this PR.

### 2026-12-04 16:05 - Review approved, website and delegation
- The reviewer approved on the second round. Round one had no Critical findings and one Warning (the PR description used bold titles instead of `###` area headings). Its suggestions were all taken: the explicit and absent admin cases now use different inputs (804c7fb), the review notes name the website PR, and the journal records the gofmt fix. One was declined: the identifier policy text stays duplicated in the cmd and runtime tests, because each package needs its own copy.
- Final gate on 6c3fc47: `make test`, `make lint` (0 issues), `make docs-graph` and `go test -race` on tokens, parser, index, format, ast and cmd pass. gofmt is clean, with no em dashes and no AI signatures.
- Website: sentrie-sh/website#110, which was still open, now replaces the Contributions page with a Composing Rules page. That page carries the fixture's policy, a results table, the missing-evidence rules, a pre-release breaking-change note and a "Rewriting a contribution" section. It also removes the `contribute` syntax, navigation, reference links and keyword highlighting. Every case on the page was run against a binary built from this branch, using the policy text exactly as printed. A `main` build confirmed that the old contribution example let `{ "user": {} }` through (`allow: true`, no reasons). #110 is back in draft until this PR merges.
- Delegation: implementer on opus (about 185K tokens), test and CI agent on sonnet (about 113K), reviewer on opus (about 139K). The parent session ran on opus.

### 2026-12-04 16:34 - Drop contribution mentions from the website
- At the user's request, sentrie-sh/website#110 no longer mentions contributions anywhere: the pre-release breaking-change notes on the Rules and Composing Rules pages and the "Rewriting a contribution" section are gone. This supersedes the 16:05 entry's description of those parts.
- The only remaining website match is "contributions are welcome" on the Why Sentrie page, about open-source contributions, so it stays. The repo's own docs only use the word in its ordinary sense (graph prose such as "contributes a `nil` type", and the README's Contributing link).
- Website build passes (80 pages); 10218 internal links resolve.
