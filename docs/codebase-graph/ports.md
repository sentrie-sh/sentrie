---
id: ports
type: System / Package
language: Go
file_path: ports/
tags: external-data, polling, https, git, push, single-flight, backoff, deployment
---

# Node: ports (External Data)

## 1. Architectural Role & Intent
Fills data declarations from outside the pack, as the `[port.*]` and `[bind.*]` tables of the [[runfile]] say ([#339](https://github.com/sentrie-sh/sentrie/issues/339)). Policies never fetch: they read [[runtime.data_store]], and this package delivers to it. `ports.go` decides when to load, and `https.go` and `git.go` load. `push.go` takes what writers send through [[api.http]].

## 2. Graph Edges (Strict Relational Data)

| Source (Subject) | Relationship (Predicate) | Target (Object) | Context / Data Payload Flow |
| :--- | :--- | :--- | :--- |
| `ports` | `DEPENDS_ON` | [[runfile]] | The checked port and bind tables, and `URLOf`. |
| `ports` | `READS_FROM` | [[index.data]] | Names, defaults and `max_age` of the declarations. |
| `ports` | `CALLS` | [[runtime.data_store]] | `Fetch`, which delivers and makes reads wait. |
| `ports` | `CALLS` | [[runtime.data_store]] | `Deliver` with `AllOrNothing`, for each write that is pushed. |
| [[api]] | `CALLS` | `ports` | The data listener finds the bind of a write and changes it. |
| `ports` | `CALLS` | [[loader]] | `DecodeDataJSON` and the size limit. |
| `ports` | `READS_FROM` | [[infra.network_sockets]] | One GET per load over `https`; for `git`, the requests of the git command. |
| `ports` | `READS_FROM` | [[infra.os_environment]] | Tokens, and the proxy and certificate variables that git may see. |
| `ports` | `MUTATES` | [[infra.filesystem]] | A temporary repository for each `git` load, removed at its end. |
| [[cmd]] | `CALLS` | `ports` | `exec`, `bench` and `serve` load; `validate` only checks. |

## 3. Interface Contracts & Public Surface

- **Signature:** `Check(rf, idx) -> error` / `Unfed(rf, idx) -> []*index.Data` / `Warnings(rf, idx) -> []string`
  - **Behavior:** Compare the runfile with the pack: binds that feed an undeclared name, declarations with neither a default nor a bind, and declarations that go stale between two loads.
  - **Side Effects:** None.

- **Signature:** `New(rf, getenv) -> (*Loader, error)`
  - **Behavior:** Prepares every bind on an `https` or `git` port and reads the credentials. Connects to nothing.
  - **Exceptions:** A credential variable that is not set, or for `git` has a control character; a bind on a `git` port on a machine without the git command.

- **Signature:** `(*Loader).LoadOnce(ctx, store) -> error`
  - **Behavior:** Loads all binds at the same time and waits. The error names each one that failed, and each that is pushed, which a command that exits cannot receive.

- **Signature:** `(*Loader).Start(ctx, store)`
  - **Behavior:** One goroutine per bind loads now and after every `refresh`, until `ctx` ends. Returns when the first loads are running, so a decision made afterwards waits for them.
  - **Side Effects:** Logs new versions, failures and recoveries.

- **Signature:** `(*Loader).Wait()`
  - **Behavior:** Returns when the loads that `Start` began have ended, soon after their `ctx` has. [[cmd]] calls it before `serve` exits, or a `git` load would leave its temporary directory behind.

- **Signature:** `NewReceiver(rf, getenv, store) -> (*Receiver, error)` / `(*Receiver).Bind(name, token) -> (*Pushed, error)`
  - **Behavior:** Prepares the binds on `push` ports; nil when there are none. `Bind` finds the dataset that a token may write. Binds of other ports look unknown.
  - **Exceptions:** A token variable that is not set or that no header can carry; `ErrUnauthorized`; `ErrUnknownBind`.

- **Signature:** `(*Pushed).Replace(ctx, body)` / `SetKeys(ctx, body)` / `DeleteKey(ctx, key) -> (version, error)`
  - **Behavior:** Change the dataset if every declaration takes the result, one write at a time.
  - **Exceptions:** `ErrMalformed`, `ErrNoDataset` (keys before the first `Replace`), `ErrNotKeyed`, `ErrRejected`.

## 4. Operational Context & Gotchas
- **Statefulness:** Each bind keeps the ETag and digest of the last dataset that every declaration took. After any failure it forgets them, because a declaration may then hold an older version than its neighbours, and a 304 would leave it there.
- **`git` runs the git command** (`run` in `git.go`), so that no git library has to be linked in. A load asks `ls-remote` for the commit of the ref and stops if that is the kept one. Else it fetches that commit without history or file contents (`--depth=1 --filter=blob:none`), and `cat-file` downloads the one file. The version is the commit that was read. Nothing stays on disk between loads. Binds on one port do not share a load.
- **Pushed data** is kept as written, next to the values that the declarations took, so that a key can be changed later. It is lost on a restart. Any accepted write renews `max_age` for the whole dataset. `SetKeys` and `DeleteKey` copy the top-level keys and check the whole dataset again: about 0.1s for 400,000 keys. A persistent map would avoid the copy but not the check.
- **Performance/Scale Notes:** Loads start `refresh` apart, counted from their beginning. After failures the wait is 1s, 2s, 4s and so on, at most `refresh` or 5 minutes. A dataset is held in memory, at most 16 MiB of JSON.
- **Dependencies Risk:**
  - **Redirects are not followed,** so neither the token nor the trust in the source moves to another host.
  - **Errors here go to the log or to the operator's terminal, never into a decision.** They hold no token. Those of git hold the URL, and a type error can quote part of the data.
  - **git sees nothing of the machine's own setup:** no configuration, credential helper, `.netrc` or `GIT_*` variable except those of certificates. Each could send credentials that the runfile does not name, or switch off a check. `gitEnv` and `gitProxyEnv` list what passes. No proxy is used for an `http` source, which is on this machine: git would hand it the credentials. The credentials reach git through its environment, since anyone on the machine can read its arguments.
  - **Killing git leaves the process that it started for the network,** which would go on downloading. `killTree` (`git_unix.go`) therefore kills the process group. On Windows nothing does, and `http.lowSpeedTime` only ends it once the source falls silent.
  - **`max_age` counts from the start of the request,** and the request asks caches on the way to revalidate.
