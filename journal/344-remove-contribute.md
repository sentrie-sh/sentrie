# 344-remove-contribute

## Binaek Sarkar (binaek89@gmail.com)

### 2026-12-04 15:50 - Pick up #344
- Goal: remove the `contribute` statement before the first release, keeping typed rules (`rule name: T`) from #266. No deprecation period, compatibility flag, replacement keyword, named-check schema or tracing redesign.
- Decision recorded on #340: a reviewer should be able to read a rule declaration and see every route to its decision; a `contribute` statement elsewhere in the policy breaks that. Named helper rules, explicit composition and structured findings cover the use cases. #340 closed as not planned, #342 and sentrie-sh/website#109 closed unmerged.
- Working from `main` (`86bfb46`) rather than reverting #266, which also added typed rules.
- Footprint on `main`: `ast/contribute.go`, `parser/contribute.go`, `index/contribute.go`, `runtime/contribute.go` and their tests, `cmd/contribute_test.go`, `lang_test/0052-contribute-rules.sentrie` and `0052b-contribute-rule-types.sentrie`, the `contribute` token in `tokens/token_kind.go`, `parser/lookups.go`, `format/format.go`, both grammars, `index/{policy,policy_stmt,rule,self_reference,validate,builtin_calls}.go`, `runtime/executor.go`, and 22 graph nodes.
- Missing-evidence semantics for the worked example, decided up front so the tests can state them: a check that requires positive evidence to pass (the region allowlist) fails closed, so a missing `region` is a `region_not_allowed` finding; a check that denies on a flag (`disabled`) only fires when the flag is `true`, so a missing flag adds no finding. A missing `admin` flag grants no override.
- No open PRs touch this area (#343 is the scratchpad rule); local `main` matches origin.
