---
id: runfile
type: System / Package
language: Go
file_path: runfile/
tags: configuration, deployment, security, operator-grant, toml
---

# Node: runfile (Deployment Runfile)

## 1. Architectural Role & Intent
Reads `sentrie.run.toml`, the operator's description of how a deployment runs a pack ([#339](https://github.com/sentrie-sh/sentrie/issues/339)). [[pack]] holds what the pack contains and asks for; this package holds what the deployment decides. It has `[capabilities]`, `[port.<name>]` and `[bind.<name>]`. Serve settings join it later. The file format is documented in `runfile/FORMAT.md`.

## 2. Graph Edges (Strict Relational Data)

| Source (Subject) | Relationship (Predicate) | Target (Object) | Context / Data Payload Flow |
| :--- | :--- | :--- | :--- |
| `runfile` | `CALLS` | [[capabilities]] | The `[capabilities]` table decodes into the grant. |
| `runfile` | `READS_FROM` | [[infra.filesystem]] | `Load` reads the file it is given. |
| [[ports]] | `DEPENDS_ON` | `runfile` | The port and bind tables, and `URLOf`. |
| [[cmd]] | `CALLS` | `runfile` | `exec`, `serve`, `bench` and `validate` load the file named by `--run` or `SENTRIE_RUN`. |

## 3. Interface Contracts & Public Surface

- **Signature:** `Parse(data []byte) -> (*Runfile, error)` / `Load(path string) -> (*Runfile, error)`
  - **Behavior:** Decodes TOML and holds every table and key to its exact spelling. `Runfile.Capabilities` is never nil: without the table it is the zero grant, which grants nothing. An empty file is valid.
  - **Side Effects:** `Load` reads the file.
  - **Exceptions:** Syntax and type errors, with `line:column` where go-toml gives one; its panic on some mistyped values becomes an error; unknown tables and keys; the errors of `Capabilities.Validate`. `Load` names the path in every error.

- **Signature:** `Runfile.Ports` / `Runfile.Binds`; `(*Runfile).URLOf(*Bind) -> (*url.URL, error)` (`runfile/ports.go`)
  - **Behavior:** `Parse` has already checked them: the adapter is `https`, `git` or `push`, and a port has only the keys of its adapter. On `https` and `git` the URL is HTTPS (or HTTP to a loopback address) and holds no credentials, `refresh` is at least 1s, `timeout` is filled in (5s, 30s for `git`). On `git` there is a `ref`, `auth` can be `basic`, and the path of a bind names a file in the repository. On `push` there is an `auth`, and `max_body` (`runfile/size.go`) is 0 when left out. Each bind names an existing port, and no declaration is in two binds. Whether the pack declares the names is for [[ports]] to check. `URLOf` puts a bind's path under its port's URL, for `https` only.
  - **Side Effects:** None.
  - **Exceptions:** Name the table. An error about a URL does not repeat it, in case someone wrote a password there.

## 4. Operational Context & Gotchas
- **Statefulness:** None. A command reads the file once, at start.
- **go-toml matches keys to struct fields case-insensitively.** `checkKeys` therefore compares the raw keys with the struct tags at every depth, because reading both `builtins` and `Builtins` is unsafe for an allow-list. A new table is covered as soon as `Runfile` has a field for it.
- **Never look for the file.** [[loader]] walks up to find a packfile; a runfile is only ever named. One found inside the pack would let the pack grant itself what it asks for.
