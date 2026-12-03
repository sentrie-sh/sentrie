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
