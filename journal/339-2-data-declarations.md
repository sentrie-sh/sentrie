# 339-2-data-declarations

## Binaek Sarkar (binaek89@gmail.com)

### 2026-12-29 13:40 - Pick up the data declarations of #339
- Second branch of the stack for #339, cut from `339-1-runfile` (#352). Layer 2 of the issue's plan is over 800 lines, so it ships as two PRs: this one, and the versioned store with readiness on top of it.
- Scope: `data` declarations in a namespace with `default` and `max_age`, `export data`, the `data <name>` expression, and removal of the packfile `[data]` table and the policy-level `data` declaration.
- Left for the next branch: the versioned store, pinning, the effect of `max_age`, versions in traces and readiness in `/health/deep`.
- Decision by the user: the clauses trail the type, both optional: `data flags: Flags default "data/flags.json" max_age "30m"`.
- Decision: another namespace reads an exported declaration by its full name, `data acme/authz/roles`. The issue says "export and `use`, the same as shapes and derives", but shapes and derives are read by full name after an export. `use` only imports modules.
- Decision: a bundled default never goes stale. It is a file in the pack, so it has no time of delivery to measure `max_age` from.

### 13:46 - Implement declarations and reads
- `data` and `max_age` are contextual words. Two adjacent identifiers were always a parse error, so no valid program changes meaning.
- A `/` after `data <name>` extends the name when an identifier follows, as in a slash-qualified derive call. `(data total) / n` divides, and `fmt` keeps the parentheses.
- A bare name resolves only in the namespace it is written in, never in a parent, as shapes and derives do. An unexported declaration may be read by its full name inside its own namespace.
- The loader reads default files in `LoadPrograms`, since only the parsed programs name them. `PackFile.DataValues` is keyed by path, so a file two declarations share is read once.
- A default is checked and bound to its type in the declaration's own scope, so `set[T]` data from a JSON array is a set. #169 did not bind it.
- Derives may read data now, with an explicit allow in `evalData` and in `walkDeriveExprSeen`. #169 refused it because its declarations belonged to a policy.
- Provisional: `exec`, `bench` and `serve` refuse a pack with a declaration that has no default. The next branch lets `serve` start and reads `unknown` instead. `validate` and `pack describe` accept the pack.
- Static kinds come from the declared type, no longer from the bundled value: a deployment may supply another value.
- `pack describe` keeps its document version. The nullable `fqn` and `target` are always set now; they stay nullable because #348 to #350 build on those fields.

### 13:52 - Review round 1
- A read now resolves where it is written. A lambda that reached another policy inside a list, through a decision import, resolved `data` in the importing policy's namespace, so one namespace's code read another's unexported data.
- Correction of the first bullet above: the parser accepts a list or an argument list without its commas, so `[data x]` changes from two elements to one read. The grammar requires the comma, so this stays a documented break.
- The default file is opened by its cleaned path, the key it is stored under. `data total / n` hints at the parentheses. A pipeline that repeats its input lists a read once.

### 14:01 - Approved
- Review round 2 approved the branch at `0f337ea`. Its one suggestion, a deleted test named in the graph, is fixed here.
- `make test`, `make lint`, `make docs-graph` and the race run on the touched packages pass.
