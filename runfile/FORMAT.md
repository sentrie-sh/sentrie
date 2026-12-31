# Runfile format

A runfile, `sentrie.run.toml`, is a TOML document that says how a deployment runs a
policy pack. The packfile, `sentrie.pack.toml`, says what the pack contains; its
`[permissions]` table is the pack's **request**. The runfile is the operator's
**grant**.

## Which file is read

- `sentrie exec`, `serve`, `bench` and `validate` read the file named by
  `--run <file>`, or by the `SENTRIE_RUN` environment variable when the flag is
  absent. An empty `SENTRIE_RUN` counts as absent. An empty or repeated `--run` is an
  error, as is a repeated `--dev-capabilities`.
- There is one runfile and no merging.
- A runfile is never picked up on its own, from the pack directory or anywhere
  else. A pack that ships one does not grant itself anything.

## Example

```toml
[capabilities]
builtins = ["all", "any", "count", "filter", "merge"]
modules = ["@sentrie/hash", "@sentrie/jwt", "@sentrie/net"]
local_modules = false
env = ["TENANT"]
deterministic_js = true
```

This pack may call five builtins, load three builtin modules and read one
environment variable, and it may not load any TypeScript or JavaScript files of its
own. JavaScript sees a pinned clock and a seeded random source.

## `[capabilities]`

| Key | Type | Meaning |
|-----|------|---------|
| `builtins` | array of strings | Builtins the pack may call, by name (`"count"`, `"now"`). |
| `modules` | array of strings | Builtin modules the pack may load, by full specifier (`"@sentrie/hash"`). |
| `local_modules` | boolean | Whether the pack may load its own TypeScript or JavaScript files. |
| `env` | array of strings | Environment variables pack code may read. A variable must also be in the pack's `[permissions] env` list. |
| `deterministic_js` | boolean | Whether `Date` and `Math.random` in every JavaScript runtime are replaced by deterministic shims (below). |

**What is not written is not granted.** A missing key grants nothing of its kind, and
without a `[capabilities]` table, or without a runfile, nothing is granted at all.

These are errors, and the command refuses to start: an unknown table or key, one
spelled with different case (`Builtins`), a key given twice, an empty name, and a
module entry without the `@sentrie/` prefix. Most syntax and type errors name the
line and column.

Names are not checked against the builtins and modules this build ships. A file
written for a newer Sentrie still loads, and a name this build does not know grants
nothing.

## `[port.<name>]` and `[bind.<name>]`

A pack declares the data it needs (`data flags: Flags`). Ports and binds say where
that data comes from. A **port** is a connection to a source. A **bind** is one
dataset on it and the declarations that it feeds. Both names are yours to choose.

```toml
[port.config_api]
adapter = "https"
url = "https://config.internal/v1"
refresh = "5m"
timeout = "2s"
auth = { bearer = { env = "CONFIG_TOKEN" } }

[bind.flags]
port = "config_api"
path = "/flags?env=prod"
data = ["acme/authz/flags"]
```

An `https` port loads the data. This one loads `https://config.internal/v1/flags?env=prod` when Sentrie starts and then
every five minutes, and gives the JSON document to `data flags` of `acme/authz`.

| Port key | Required | Meaning |
|-----|------|---------|
| `adapter` | yes | `"https"`. For the others, see [Data in a git repository](#data-in-a-git-repository) and [Pushed data](#pushed-data). |
| `url` | yes | Address of the source, without a user name, password, query or fragment. `http://` is accepted only for `localhost` and loopback addresses. |
| `refresh` | yes | Time between the starts of two loads. At least `"1s"`. |
| `timeout` | no | Limit on one load, from the request to the last byte. `"5s"` by default. |
| `auth` | no | `{ bearer = { env = "NAME" } }` sends the value of the variable `NAME` as a bearer token. The token itself is never written in the file. It needs no `env` grant, and it is an error if the variable is not set when the pack is run. |

| Bind key | Required | Meaning |
|-----|------|---------|
| `port` | yes | Name of the port. |
| `path` | yes | Path of the dataset under the port's `url`. It starts with `/` and may have a query. |
| `data` | yes | Full names of the declarations to feed. |

These are errors: a bind to a port that does not exist, a declaration in two binds, a
name that the pack does not declare, a `path` with `//`, `.` or `..` in it, an `env` that
cannot be a variable name, and a bind called `default` or `data-file`, which is what
traces call values that no bind delivers.

### How data is loaded

- The answer must have status 200 and hold one JSON document of at most 16 MiB. A name
  that occurs twice in an object is an error, as in every other kind of data.
  Redirects are not followed, so a token never reaches another host.
- Every declaration checks the document against its own type. One that rejects it keeps
  its last value, and the others take the new one.
- An `ETag` is sent back as `If-None-Match`, and a 304 confirms the value. Traces and
  `/health/deep` show the `ETag` as the version, or the SHA-256 of the document.
- `max_age` in the pack counts from the start of the load that last delivered or
  confirmed the value. `serve` and `validate` warn about a `refresh` that is not shorter
  than `max_age`.
- One load per bind runs at a time. After a failure the next one starts after 1s, then
  2s, 4s and so on, but never later than `refresh` or five minutes.
- Why a load failed is in the log. A decision's error says only that it failed, because
  API clients see it.

### Data in a git repository

A `git` port loads files from a branch or tag of a repository.

```toml
[port.policy_data]
adapter = "git"
url = "https://github.com/acme/policy-data.git"
ref = "main"
refresh = "1m"
auth = { basic = { user = "x-access-token", password = { env = "POLICY_DATA_TOKEN" } } }

[bind.teams]
port = "policy_data"
path = "data/teams.json"
data = ["acme/authz/teams"]
```

`url` and `refresh` are as for an `https` port, and everything in
[How data is loaded](#how-data-is-loaded) applies too, except for the version. These keys
differ:

| Port key | Required | Meaning |
|-----|------|---------|
| `adapter` | yes | `"git"`. |
| `ref` | yes | The branch or tag to load. If the repository has a branch and a tag of that name, the load fails: write `refs/heads/<name>` or `refs/tags/<name>`. |
| `timeout` | no | Limit on one load. `"30s"` by default. |
| `auth` | no | `{ basic = { user = "USER", password = { env = "NAME" } } }` or `{ bearer = { env = "NAME" } }`. GitHub and GitLab take a token as the password of `basic`. |

The `path` of a bind is that of a JSON file, from the top of the repository, without a
leading `/`.

- Sentrie reads the repository itself. It needs no `git` on the machine and uses no git
  configuration, saved credentials or `.netrc`.
- Each load asks the source for the commit of `ref`. If that has changed, it downloads the
  commit and the file, without history or the other files. The file is checked against the
  commit's id, so it cannot be anything but what that commit holds.
- A load keeps everything in memory, at most 64 MiB besides the file. That is enough for the
  directories of a repository with hundreds of thousands of files. From a source that cannot
  leave out the other files, everything in the commit must fit in it.
- The version in traces and `/health/deep` is the commit.
- Every bind loads on its own, so two files of one repository can come from different
  commits for a moment. Put values that must change together into one file.
- The source must speak version 2 of the git protocol over HTTPS, as GitHub and GitLab do.
  Redirects are not followed, so write the address in full: GitLab needs the `.git` at its
  end. SSH addresses, submodules, symbolic links and files in Git LFS are not supported.

### Pushed data

A `push` port waits for writers to send the data to a running `serve`.

```toml
[port.entitlements_feed]
adapter = "push"
auth = { bearer = { env = "FEED_TOKEN" } }
max_body = "10MB"

[bind.entitlements]
port = "entitlements_feed"
data = ["acme/authz/entitlements"]
```

| Port key | Required | Meaning |
|-----|------|---------|
| `adapter` | yes | `"push"`. |
| `auth` | yes | The variable that holds the token writers must present. `serve` does not start if it is not set. |
| `max_body` | no | Largest request to accept, such as `"500KB"` or `"16MiB"`. `"16MiB"` by default. |

A bind on a push port has no `path`: writers address it by its name.

| Request | Effect |
|-----|---------|
| `PUT /data/<bind>` | The JSON document in the body becomes the dataset. |
| `PATCH /data/<bind>` | Sets each top-level key of the JSON object in the body, and keeps the others. `null` is a value; it does not remove a key. |
| `DELETE /data/<bind>/<key>` | Removes one top-level key, with a `/` in it written as `%2F`. It succeeds if there is none. The key `""` can only be removed with a `PUT`. |

- `serve` takes writes on a listener of its own, set by `--data-listen` (`local`) and
  `--data-port` (`7530`). It opens only if a bind uses a push port, serves plain HTTP
  and answers nothing else.
- Every request needs `Authorization: Bearer <token>`. A token can write only the binds
  of the ports it belongs to.
- The first write must be a `PUT`. Until then `PATCH` and `DELETE` get a 409, so that a
  rule never takes a key that was not sent yet for one that does not exist.
- A write is checked against the type of every declaration that the bind feeds. If one
  rejects it, none takes it, and the writer gets a 422 that says why.
- An accepted write answers with the new version, a number that counts the writes of the
  bind. Traces and `/health/deep` show it. `max_age` counts from the last accepted write
  of any key, so it shows that the writer is alive, not that each key is recent.
- `serve` holds the data in memory only. After a restart, writers must send a `PUT` again,
  so a dataset that grows by `PATCH` must stay below `max_body`. Until that `PUT`, a
  declaration with a default answers from it, and `/health/deep` is healthy.
- With several replicas, each needs every write. `/health/deep` answers 503 until data
  without a default has arrived, so writers must reach replicas that are not ready.

### What a decision sees

- `serve` starts at once and loads in the background. A rule that reads data with no
  value, or with one older than its `max_age`, waits for the load that is running. If
  that load fails, or none is running, the rule fails.
- A `default` is the fallback of a declaration that has a bind: it is the value until a
  load has succeeded, and `serve` does not wait. `/health/deep` then stays healthy and
  shows the bind `default`. A default does not replace a loaded value that is older than
  its `max_age`. Leave the default out if the pack must not decide without the real data.
- Nothing loads pushed data, so a rule that reads it before the first `PUT` does not
  wait: it gets the default, or fails.
- `exec` and `bench` load every bind once and wait before they evaluate. Data that does
  not load, as pushed data never does there, has its default, with a warning. Without a default, the command fails.
  A `bench` run that lasts longer than a `max_age` fails too, since it does not load again.
- `--data-file <file>` on `exec` and `bench` supplies data from a JSON object whose keys
  are full names of declarations. Its values win over defaults and binds and never go
  stale. A bind loads only for data that the file leaves out, and not at all, token
  included, when the file has all of it.
- `validate` checks the tables against the pack. It loads nothing and reads no token.

## Without a runfile

- `exec`, `serve` and `bench` grant nothing, so a pack that calls a builtin or loads a
  module does not load.
- `--dev-capabilities`, on the same three commands, grants everything. It is for
  development: it prints a warning, and the trace of every decision made under it
  carries `"dev_capabilities": true` in its root `meta`. It wins over the lists in a
  runfile, but `deterministic_js` still applies. Pack code still reads only the
  variables that the pack asks for.
- `validate` checks the pack alone. With a runfile it also checks the grant.
- `pack describe` never reads a runfile, since it evaluates nothing.

## What is checked, and when

After the pack is parsed, indexed and validated, and before it is executed or
served, every use is checked against the grant. Each denial is reported with its
source span, and the command fails:

```
policy.sentrie:4:21-26: builtin "count": not granted by the runfile
```

A `use` that is not granted is reported the same way, at the `use` statement,
as `module "@sentrie/hash"` or `local module "./helper"`.

- **Builtins:** every call to a native builtin, in rules, policy `let`s, fact
  defaults, export attachments and derive bodies. A name shadowed by a `let`, a
  lambda parameter or a derive is not a builtin call.
- **Builtin modules:** every `use ... from @sentrie/<name>` statement.
- **Local modules:** every `use ... from "./path"` and `use ... from @local/...`
  statement, when `local_modules` is not `true`.
- **`require()` in TypeScript:** every module a `use` loads is compiled, and each
  static `require("...")` (every `import` compiles to one) in pack-local code is
  checked against `modules` and `local_modules`, following pack-local requires
  transitively. So `serve` refuses to start instead of failing the first request
  that reaches the module.

- **Environment variables:** a variable the pack asks for and the runfile does not
  grant is a warning, not an error. Pack code reads it as `undefined`.

The runtime enforces the same grant again:

- Builtin dispatch refuses a builtin that is not granted.
- Module resolution refuses a module that is not granted, including a dynamic
  `require(expr)` that the load-time scan cannot see.

Runtime denials wrap the same `not granted by the runfile` error.

## Nondeterministic sources

`sentrie validate` prints a warning for every nondeterministic source a pack uses,
whether or not a runfile is given. These sources are the `now` and
`now_ms` builtins, `@sentrie/time.now`, `@sentrie/uuid.v4`, `v6` and `v7`, and
`@sentrie/js.random`. To forbid them, leave them out of `builtins` and `modules`, and leave
`local_modules` off: a pack's own TypeScript can call `Date.now()` and
`Math.random()` directly.

## Deterministic JavaScript

With `deterministic_js = true`, every JavaScript runtime gets these replacements
before any module code runs:

- `Date.now()`, `new Date()` and `Date()` return the execution's start time in
  milliseconds, the same instant `@sentrie/time.now` reports in seconds. Every
  other form, such as `new Date(0)`, `Date.parse` and `Date.UTC`, behaves as
  usual, and `class X extends Date` keeps working. Pack code cannot recover the
  real `Date` by replacing `Function.prototype.bind`, `apply` or other shared
  intrinsics: the shim captures what it needs before any pack code runs.
- `Math.random()` draws from a pseudo-random stream seeded from the execution
  start time (to the nanosecond, so a replay must carry nanosecond precision)
  and the module function being called.

Each module call is therefore reproducible from its execution start time. The
stream restarts on every call, so two calls to the same function in one
execution see the same sequence. Module top-level code runs once, when the
module first loads, before any execution: there the clock reads `0`.

Only `Date` and `Math.random` are covered. `@sentrie/uuid.v4`, `v6` and `v7`
still return fresh values on every call; to forbid them, leave `@sentrie/uuid`
out of `modules`. `sentrie validate` warns about every nondeterministic source
whether or not the shims are on.
