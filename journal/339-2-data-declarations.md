# 339-2-data-declarations

## Binaek Sarkar (binaek89@gmail.com)

### 2026-12-29 13:40 - Pick up the data declarations of #339
- Second branch of the stack for #339, cut from `339-1-runfile` (#352). Layer 2 of the issue's plan is over 800 lines, so it ships as two PRs: this one, and the versioned store with readiness on top of it.
- Scope: `data` declarations in a namespace with `default` and `max_age`, `export data`, the `data <name>` expression, and removal of the packfile `[data]` table and the policy-level `data` declaration.
- Left for the next branch: the versioned store, pinning, the effect of `max_age`, versions in traces and readiness in `/health/deep`.
- Decision by the user: the clauses trail the type, both optional: `data flags: Flags default "data/flags.json" max_age "30m"`.
- Decision: another namespace reads an exported declaration by its full name, `data acme/authz/roles`. The issue says "export and `use`, the same as shapes and derives", but shapes and derives are read by full name after an export. `use` only imports modules.
- Decision: a bundled default never goes stale. It is a file in the pack, so it has no time of delivery to measure `max_age` from.
