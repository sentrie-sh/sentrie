# 339-4-https-port

## Binaek Sarkar (binaek89@gmail.com)

### 2026-12-29 14:50 - Pick up ports and binds of #339
- Fourth branch of the stack for #339, cut from `339-3-data-store` (#354). It is layer 3 of the issue's plan.
- Scope: `[port.*]` and `[bind.*]` in the runfile, the `https` adapter with refresh, timeout, bearer auth and ETag, and the commands that start it.
- Left out: the `push` and `git` adapters (layers 4 and 5), and `[serve]` (#39).
- Decisions before starting:
  - `exec` and `bench` load every bind once and wait for it before they evaluate. Otherwise a declaration with both a default and a bind would answer from the default. `serve` loads in the background, and reads wait, as the user decided for #354.
  - `refresh` is required and `timeout` defaults to 5s, below the evaluation deadline of 10s, so a hung source fails a waiting read with its own reason.
  - After a failed load the next try comes after 1s, then 2s, 4s and so on, never later than `refresh`.
  - Plain `http` is allowed only to a loopback address, for a sidecar or development.
  - The reason a load failed goes to the log and not into a decision's error, which API clients see: it can hold hosts and parts of the data.

### 14:57 - Ports, binds and the https source
- New package `ports` fills the store. `runfile` holds and checks the tables, and `cmd` starts the loads.
- Added `DataDelivery.Unchanged` to the store. A 304 or the same body moves only the time that `max_age` counts from, so a large dataset is not checked again and memoized calls stay cached at every refresh.
- The kept ETag is dropped after any failure. If only some declarations took version 2 and the source went back to version 1, a 304 would have left the others on 2.
- Redirects are not followed. The operator can name the final address, and a token never moves to another host.
- A bind may not be called `default`, the name traces use for a value from the pack.
- The warning also covers a `refresh` equal to `max_age`, not only a longer one as in the issue: the value then expires just as the next load begins.
- With a default and a bind, `serve` answers from the default until the first load has finished. That is what the issue says, and FORMAT.md warns about it.
- Changed from #354: the error of a waiting rule no longer repeats why the load failed. Now that loads talk to real hosts, that text can hold parts of the data, and API clients see it.
- Tried with a local source: a slow first load, 304s past `max_age`, a new version, a wrong type, an outage with recovery, a hanging source and a stop during a load. All behaved as described above.

### 15:01 - Review of ports and binds
- A type error quotes the value, so a wrong 5 MB dataset put 5 MB into the log at every retry. The store now cuts that text.
- The source uses the transport directly instead of `http.Client`: it follows no redirect and its errors do not hold the address.
- A source that reuses an ETag for a new body gets the digest as its version, so a trace never shows one version for two values.
- The runfile rejects a value for `env` that cannot be a variable name, without repeating it: it may be the token itself. It also rejects `//` in a path and an empty bind name.
- **Open, for the user:** with a default and a bind, `serve` answers from the default for as long as the source is down, and `/health/deep` says healthy. The issue asks for that, but it conflicts with the later decision that a failed load fails, and a default of `[]` for a deny list then allows everyone.

### 15:09 - Ports approved
- The review approved everything except the open question about defaults, which is the user's.
- `make test`, `make lint`, `make docs-graph` and the race runs pass, `ports` and `runfile` included. All 57 deliberate breaks were caught by a test.

### 15:12 - A default is the fallback
- Decided by the user: when a source is down at startup, rules answer from the default. `serve` already did.
- `exec` and `bench` failed in that case, which contradicts it. They now wait for the load and then use the default, with a warning. They still fail when some data has no value.
- A default does not replace a loaded value that is past its `max_age`: the issue calls it the value until a bind delivers one.

### 15:14 - Fallback approved
- The review approved it, and its suggestions are in: the warning names each declaration on its default, and the error names what has no value. The full gate passes.
- Raised by the user: `exec` cannot receive a push. Proposed, not decided: `exec` and `bench` treat a push bind as one that did not load, and a `--data-file` flag, like `--fact-file`, supplies data by its full name.
