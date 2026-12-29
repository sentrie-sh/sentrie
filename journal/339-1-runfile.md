# 339-1-runfile

## Binaek Sarkar (binaek89@gmail.com)

### 2026-12-29 11:18 - Pick up layer 1 of #339
- Bottom layer of the stack for #339. Cut from `337-1-pack-describe` (#347) instead of `main`, because both change the validate pipeline in `cmd/validate.go`. It is rebased onto `main` once #347 merges.
- Scope: the `sentrie.run.toml` loader, `--run` and `SENTRIE_RUN`, file then env then flag precedence, and `[capabilities]` replacing the JSON capabilities file, with default deny, `--dev-capabilities` and the `env` grant.
- Left for later layers: data declarations, the store, ports and binds. `[serve]` belongs to #39.
- Decision by the user: `sentrie pack describe` is exempt from the default deny. It is informational and evaluates no rule, so it describes any valid pack without a runfile.

### 11:19 - Settle what #339 leaves open
- Decision by the user: a key missing from `[capabilities]` denies everything of that kind. In the JSON file it allowed everything (#168), so a converted file must spell out each key it relied on.
- Decision by the user: `sentrie validate` checks the grant only when a runfile is given through `--run` or `SENTRIE_RUN`. Without one it checks the pack alone, so pack authors and CI need no runfile.
- The website docs are in sentrie-sh/website#114.

### 11:24 - Implement the runfile and default deny
- New package `runfile` loads `sentrie.run.toml`. `capabilities` keeps only the grant and its membership questions, and its JSON parser, version field and `CurrentVersion` are gone. This replaces the file format of #168: absent keys now deny.
- go-toml matches keys case-insensitively, so the loader compares the raw keys with the exact spellings, as the JSON loader did.
- Decision: the zero grant denies everything and a nil grant means none applies. Only `validate` without a runfile and `pack describe` pass nil. `resolveGrant` never returns it to a command that evaluates.
- Decision: `--dev-capabilities` is a flag on the grant (`Unrestricted`) with no TOML key, so a runfile cannot ask for it and the executor can mark traces from the grant alone. It wins over the runfile's lists. `deterministic_js` restricts rather than grants, so it still applies.
- Decision: a variable the pack asks for but the runfile does not grant is a warning. It reads as `undefined`, which could change a decision silently otherwise.
- Decision: `bench` follows `exec`, since it evaluates.
- A denial ends with a line saying how to grant it. Without that, the first run after upgrading only says "not granted".
- Existing command tests that are not about the grant now run with `--dev-capabilities`.

### 11:31 - Act on the first review
- The review found no way to run without a grant, but three gaps around it. All three are fixed.
- A rule that failed before it began evaluating, such as one whose `use` module throws at load, had no trace and so no development mark. The mark moves from `execRuleFrom` to where `ExecRule` and `ExecPolicy` report an output, and gives such a rule a root node.
- cling keeps the first of a repeated flag, so a wrapper that appended a narrower `--run` ran with the wider one. A repeated `--run` or `--dev-capabilities` is now an error.
- An empty `--run`, as from an unset variable, made `validate` skip the grant check without a word. It is now an error too. An empty `SENTRIE_RUN` still counts as absent.
- go-toml panics on a date given for a list. `Parse` turns the panic into an error.
- The example pack gets a sample runfile. #339 says it needs a grant.
- Left out: a mark in the table output of `exec`. The table shows no trace, and stderr carries the warning.
- Subagents: Sonnet for tests and CI, Opus for the review.

### 11:38 - Reviewed and ready to push
- The second review approved the branch with no findings left. Tests cover the fixes, and the full local gate passes.
- Next: rebase onto `main` once #347 has merged. Layer 2, data declarations, waits for the rest of the pack describe stack.
