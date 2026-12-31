---
id: capabilities
type: System / Package
language: Go
file_path: capabilities/
tags: sandboxing, configuration, security, operator-grant, allowlist
---

# Node: capabilities (Operator Capabilities Grant)

## 1. Architectural Role & Intent
The operator's grant: which builtins, which `@sentrie/*` modules and which environment variables a pack may use, and whether it may load its own TypeScript or JavaScript files ([#168](https://github.com/sentrie-sh/sentrie/issues/168), [#339](https://github.com/sentrie-sh/sentrie/issues/339)). It is the counterpart of [[pack]]'s `[permissions]` table, which is the pack's request. The package is a leaf that answers membership questions; [[runfile]] fills it from the `[capabilities]` table. The checks live in [[index]] (load time, with spans) and in [[runtime.eval_call]], [[runtime.js.registry]] and [[runtime.js.stdlib]] (runtime).

## 2. Graph Edges (Strict Relational Data)

| Source (Subject) | Relationship (Predicate) | Target (Object) | Context / Data Payload Flow |
| :--- | :--- | :--- | :--- |
| `capabilities` | `LAYERED_ON` | [[constants]] | `APPNAME` forms the required `@sentrie/` prefix of module entries. |
| [[runfile]] | `CALLS` | `capabilities` | The `[capabilities]` table decodes into `Capabilities`, which `Validate` then checks. |
| [[cmd]] | `CALLS` | `capabilities` | `exec`, `serve` and `bench` always pass a grant; `validate` passes one only with a runfile; `pack describe` passes nil. |
| [[index]] | `READS_FROM` | `capabilities` | `CheckCapabilities` asks `AllowsBuiltin`, `AllowsModule` and `AllowsLocalModules` for every builtin call and `use`. |
| [[runtime.executor]] | `READS_FROM` | `capabilities` | `WithCapabilities` stores the grant for builtin dispatch, installs it on the JS registry, and marks traces under `Unrestricted`. |
| [[runtime.js.registry]] | `READS_FROM` | `capabilities` | `PrepareUse` and `LoadRequire` refuse ungranted modules, including `require()` inside TypeScript. |
| [[runtime.js.stdlib]] | `READS_FROM` | `capabilities` | `AllowsEnv` filters the `env` object; `DeterministicJS` installs the shims. |

## 3. Interface Contracts & Public Surface

- **Signature:** `Capabilities` - `{ Builtins []string, Modules []string, LocalModules bool, Env []string, Deterministic bool, Unrestricted bool }`
  - **Behavior:** TOML keys `builtins`, `modules`, `local_modules`, `env`, `deterministic_js` (field `Deterministic`). The zero value grants nothing. `Unrestricted` grants everything; it has no TOML key, and only `--dev-capabilities` sets it.
  - **Side Effects:** None.
  - **Exceptions:** None.

- **Signature:** `(*Capabilities).Validate() -> error`
  - **Behavior:** Rejects empty builtin and variable names, and module entries without the `@sentrie/` prefix. It deliberately does not check names against this build's builtins and modules, so a file written for a newer build loads and an unknown name grants nothing.
  - **Side Effects:** None.
  - **Exceptions:** The first bad entry, prefixed with its key.

- **Signature:** `(*Capabilities).AllowsBuiltin(name) -> bool` / `AllowsModule(key) -> bool` / `AllowsLocalModules() -> bool` / `AllowsEnv(name) -> bool` / `DeterministicJS() -> bool`
  - **Behavior:** Membership tests. Every method is nil-safe, and a nil receiver allows everything. `DeterministicJS` turns on the seeded `Date`/`Math.random` shims in [[runtime.js.stdlib]].
  - **Side Effects:** None.
  - **Exceptions:** None.

## 4. Operational Context & Gotchas
- **Statefulness:** A grant is read-only once a command has resolved it, and is shared by the index check, the executor and the JS registry.
- **Nil and zero are opposites.** The zero grant denies everything. Nil means no grant applies, for callers that only inspect a pack (`validate` without a runfile, `pack describe`) and for tests. A command that evaluates a pack must never pass nil; `resolveRunfile` in [[cmd]] guarantees that.
- **Three checks, two times.** `index.CheckCapabilities` covers Sentrie source; `runtime.CheckModuleGrants` scans static `require("...")` calls in compiled pack TypeScript at load; the registry gate in `LoadRequire` catches everything at run time, including dynamic `require(expr)`. Dropping the runtime gate opens a gap; dropping the load-time scan only delays the failure to the first request.
- **Membership is a linear scan.** That is fine for hand-written lists, and it runs once per builtin dispatch.
- **Only `env` is intersected with the pack's permissions.** `fs_read` and `net` gate nothing yet ([#316](https://github.com/sentrie-sh/sentrie/issues/316)).
