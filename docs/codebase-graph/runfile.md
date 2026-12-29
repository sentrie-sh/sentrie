---
id: runfile
type: System / Package
language: Go
file_path: runfile/
tags: configuration, deployment, security, operator-grant, toml
---

# Node: runfile (Deployment Runfile)

## 1. Architectural Role & Intent
Reads `sentrie.run.toml`, the operator's description of how a deployment runs a pack ([#339](https://github.com/sentrie-sh/sentrie/issues/339)). [[pack]] holds what the pack contains and asks for; this package holds what the deployment decides. Today it has one table, `[capabilities]`. Serve settings, ports and binds join it later. The file format is documented in `runfile/FORMAT.md`.

## 2. Graph Edges (Strict Relational Data)

| Source (Subject) | Relationship (Predicate) | Target (Object) | Context / Data Payload Flow |
| :--- | :--- | :--- | :--- |
| `runfile` | `CALLS` | [[capabilities]] | The `[capabilities]` table decodes into the grant. |
| `runfile` | `READS_FROM` | [[infra.filesystem]] | `Load` reads the file it is given. |
| [[cmd]] | `CALLS` | `runfile` | `exec`, `serve`, `bench` and `validate` load the file named by `--run` or `SENTRIE_RUN`. |

## 3. Interface Contracts & Public Surface

- **Signature:** `Parse(data []byte) -> (*Runfile, error)` / `Load(path string) -> (*Runfile, error)`
  - **Behavior:** Decodes TOML and holds every table and key to its exact spelling. `Runfile.Capabilities` is never nil: without the table it is the zero grant, which grants nothing. An empty file is valid.
  - **Side Effects:** `Load` reads the file.
  - **Exceptions:** Syntax and type errors, with `line:column` where go-toml gives one; its panic on some mistyped values becomes an error; unknown tables and keys; the errors of `Capabilities.Validate`. `Load` names the path in every error.

## 4. Operational Context & Gotchas
- **Statefulness:** None. A command reads the file once, at start.
- **go-toml matches keys to struct fields case-insensitively.** `checkKeys` therefore compares the raw keys with the struct tags, because reading both `builtins` and `Builtins` is unsafe for an allow-list. A new table with its own keys needs its own `checkKeys` call.
- **Never look for the file.** [[loader]] walks up to find a packfile; a runfile is only ever named. One found inside the pack would let the pack grant itself what it asks for.
