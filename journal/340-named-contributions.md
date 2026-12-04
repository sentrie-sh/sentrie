# 340-named-contributions

## Binaek Sarkar (binaek89@gmail.com)

### 2026-12-03 11:26 - Pick up #340
- Goal: an optional `as <fieldName>` label on `contribute`, and a `contributions` summary on `ExecutorOutput` with one entry per named check (`applied`, `skipped_when_false`, `skipped_when_unknown`, `skipped_undefined`), carrying `valueIndex` for list rules and `state` for boolean and trinary rules.
- Reviewed the issue against `main` (`86bfb46`) before pickup and added the gaps to the issue body:
  - The summary travels as its own return value from `evaluateRuleOutcome` through `execRule` to `ExecutorOutput`. It is not a `Decision` field: `Decision.reported()` keeps only `State` and `Value`, and `execRule` puts the decision into the trace with `box.Object(d)`.
  - "Omit on failure" also covers failures after the contributions applied: an exported attachment error and the callable-decision check in `ExecRule`, plus the output built in `runtime/rule_error.go`.
  - The formatter (`format/format.go`) and the `format` graph node are in scope, which the original criterion 5 left out.
  - The summary is not added to the `import decision` envelope (`runtime/imports.go` builds it from fixed keys). Decision: importers do not see a callee's contributions.
  - `POST /decision` encodes `ExecutorOutput` directly, so the field reaches HTTP with no API change; one HTTP test is added to criterion 3.
- Checked that a contribution to a rule that imports its decision is rejected by the index (probe pack: "the rule imports its decision from another policy"), so a list rule's base is never an envelope and `valueIndex` is the list length at the append.
- #341 (consistent `decision.value` encoding) was closed as filed in error, so `state` here is encoded like `decision.state`: `"true"`, `"false"`, `"unknown"`.
- No open PRs; local `main` matches origin. Branch and worktree `worktrees/340-named-contributions` off local `main`.
- Size estimate is well under the 800-line stacking threshold, so this is one PR.

### 2026-12-03 11:38 - Parse, format and index the contribution label
- `ast.ContributeStatement` gains `Name` and `NameRange`, set through a `WithName` helper so `NewContributeStatement` keeps its signature and existing callers compile unchanged.
- The parser reads `as` right after the rule name and then exactly one token with `advanceNameOrKeyword`, as `attach` does, so `contribute deny as when when x { ... }` is the label `when` guarded by `x`, and `as` casts inside the guard or body are untouched.
- The formatter prints ` as <name>` between the rule name and ` when`. A probe file with a keyword label, a `when` label with casts in guard and body, and an anonymous contribution formats unchanged and passes `fmt --check`.
- The index rejects a second contribution with the same label on one rule, reporting both label locations (`duplicate contribution name '<n>' on rule '<r>' at <span>: already declared at <span>`). The check sits after the existing target and literal checks, so a broken contribution reports its own problem first. The same label on different rules passes. The label is copied to `index.Contribution.Name` and registered nowhere else, so it is not a binding.

### 2026-12-03 11:38 - Report contribution outcomes in the rule result
- `ContributionOutcome`, `ContributionResult` live in `runtime/contribute.go` beside the code that produces them rather than a new file, so `runtime.contribute` stays the one node for them.
- `evalContribution` returns the outcome instead of a bool. The guard switch on `box.TrinaryFrom` splits false from unknown (undefined and null guards are unknown); the trace meta keeps `skipped: "when"` for both, and gains `name` only for a labelled contribution.
- `applyContributions` builds the summary from its own loop: `valueIndex` is `len(items)` just before the append, `state` is the `tv` it already ORs in. It returns `(*Decision, []ContributionResult, error)`, nil summary on error and for a rule with no labels.
- `evaluateRuleOutcome` and `execRule` return the summary as its own value. `execRule` drops it on an attachment error, `execRuleFrom` drops it on the callable-decision check, and `withRuleError` clears it, so a failed rule never carries it.
- Other `ExecutorOutput` sites: `ExecPolicy` takes `execRuleFrom`'s outputs unchanged, so it gets the field; the `import decision` envelope (`executorOutputEnvelope`) is built from fixed keys and does not carry it; `eval_ident.go`'s rule reference ignores it. `cmd exec --output json` encodes `ExecutorOutput` directly and shows it. `cmd exec --output table` is left as is: it lists decisions, values, errors and attachments, and the issue asks only for the JSON contract.
- Probe pack (`exec --output json`): the issue's deny example gives `account_disabled` applied at `valueIndex` 1 after a base element, an anonymous contribution taking index 2, `skipped_undefined`, `skipped_when_unknown` for a missing-field guard and `skipped_when_false`; a boolean rule with two named grants reports `state: "true"` and `state: "false"`; a trinary `yield unknown` reports applied with `state: "unknown"`.
- Existing runtime tests needed only the wider return lists of `evaluateRuleOutcome` and `execRule`.

### 2026-12-03 11:39 - Grammar and graph for contribution labels
- `grammar/grammar.ebnf` and `grammar/grammar.peg`: `contributeDecl` takes `('as' fieldName)?` before the guard, and the production's comment says the label is one token, read before the guard, not a binding, and unique per rule. The shared keyword-as-name comment already names `fieldName`, so it needed no change; the `advanceNameOrKeyword` doc comment in `parser/parser.go` now lists the label position.
- Graph: `parser.contribute`, `index.contribute`, `runtime.contribute`, `format`, `grammar`, `ast`, `parser.parser`, `runtime` (the `ExecutorOutput` contract), `runtime.executor` (wider `execRule` and `evaluateRuleOutcome` returns, where the summary is dropped) and `api.handle_decision` (the field in responses, absent on failure). `make docs-graph` passes.

### 2026-12-03 11:45 - Test named contribute checks
- Tests: parser (named, keyword, `when` label, casts, error shapes), format round trip, index (duplicate label reports both locations, same label on two rules, label shares names with let/rule/shape, label unreadable as an identifier), runtime `contribute_named_test.go` (four outcomes, boolean and trinary states, JSON zero index and false state, omitted without named checks, omitted after a later failure and after a failed attachment, reorder with identical text, `meta.name`), api `POST /decision`, and fixture `0062-named-contributions.sentrie`.
- Decision: an unresolved label in an expression is an index error ("identifier not found"), so that check lives in the index suite, not the runtime.
- Bite proofs: parser, format, fixture and api fail behaviourally with the production file reverted from main; index and runtime fail to compile (new API). `TestParseNamedContributeErrors` also passes on main because those inputs were already errors; it guards the new grammar.
- Gate: make test, make lint, make docs-graph, race on parser/index/format/ast/api/cmd, gofmt, em dash and signature checks all clean.

### 2026-12-03 11:44 - Website docs and delegation record
- Acceptance criterion 5's rules-reference update lives in `sentrie-sh/website`: branch `340-named-contributions` cut from `origin/next` (local `next` did not exist), commit `8b8ebe1`. It adds a "Naming contributions" section to `reference/rules.md` (deny-list example with JSON output, outcome table, a boolean example with several grants, naming rules, where the summary appears), the duplicate-name row in its errors table, and `contributions` in the `POST /decision` response fields in `running-sentrie/serving-policies.md`.
- Every example output and the duplicate-name text came from a binary built from this branch, run on probe packs in the scratchpad. A probe also confirmed a keyword label (`default`) and labels sharing a `let` or rule name.
- The website ignores only `PR_DESCRIPTION.md`, so its PR description draft stays in the scratchpad rather than the website worktree.
- Implementer, test and review roles ran as separate subagents with shared briefs in the scratchpad. The runtime and index bite proofs are compile failures against main (new API), which the test agent recorded as such.
- _Model: claude-opus-5-5, subagents: 1x opus (implementer, ~144k tokens), 1x sonnet (tests and gate, ~120k tokens)_

### 2026-12-03 11:48 - Tighten the named contribute tests
- Review follow-up: `TestParseNamedContributeErrors` now asserts each case's error text, and `TestNamedContributeImportedDecisionState` covers an imported decision yielded by a named boolean contribution (state true and false, with JSON).

### 2026-12-03 11:49 - Review loop closed
- First review: `VERDICT: CHANGES` with one warning: the PR description claimed every new test failed on main, but `TestParseNamedContributeErrors` passed there. Suggestions: assert the parser error messages, cover an imported decision as a named boolean contribution's value, list every journal entry in the PR description, and a backwards journal timestamp.
- The test agent took the two test suggestions (`7175edf`). With the messages asserted, `TestParseNamedContributeErrors` now fails on main in 3 of 4 cases, so the description's claim is true again. The PR description's journal list and a pointer to the website PR were fixed in the description file.
- Declined: rewriting the out-of-order 11:44 entry, because the journal is append-only.
- Second review: `VERDICT: APPROVE`, no findings. Final checks after the last commit: `make test` (gate-test2.log), gofmt, vet on parser and runtime, em dash and signature scans, all clean.
- _Model: claude-opus-5-5, subagents: 1x opus (review, two rounds, ~145k tokens), 1x sonnet (test follow-up, ~124k tokens cumulative)_

### 2026-12-03 12:18 - Codecov patch coverage
- Codecov reported 7 uncovered patch lines: 5 in `ast/contribute.go` and 2 in `runtime/executor.go`. CI runs `go test -coverprofile` without `-coverpkg`, so AST code only counts as covered by the `ast` package's own tests.
- Added `AstTestSuite.TestContributeStatementName` (`ast/contribute_test.go`) for `WithName`, `NameRange` and both `String` forms. On main it does not compile (`WithName` is new).
- The two `executor.go` lines are the `ResolvePolicy` and `PushRefStack` error returns in `execRule` (lines 456 and 466), uncovered by the runtime suite on main too (local `-coverprofile` run). They appear in the patch only because the return list widened, so they are left as they are rather than adding tests for paths this change does not touch.
