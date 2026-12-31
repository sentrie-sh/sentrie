# 339-3-data-store

## Binaek Sarkar (binaek89@gmail.com)

### 2026-12-29 13:47 - Pick up the store and readiness of #339
- Third branch of the stack for #339, cut from `339-2-data-declarations` (#353). It completes layer 2 of the issue's plan.
- Scope: the versioned store, one pinned version per decision, the effect of `max_age`, `unknown` for data that is not ready, versions in traces, typed lets checked once per version, readiness in `/health/deep`, and `serve` starting without a value.
- Left for the port and push layers: binds, deliveries, and structural sharing inside a dataset, which only `PATCH` needs.

### 13:49 - A read of data that is not ready fails the rule
- The issue says such a read gives `unknown`, so that "not synced yet" cannot fail open. Probed every operator on a plain `unknown`: `!=`, `not in`, `is not empty`, `is defined` and `is not <type>` all answer true, a ternary takes its else branch, and `default true when unknown` gives true. `user not in data blocklist` would therefore allow everyone until the list arrives.
- Decision (provisional, for the user to confirm): the read raises an error. The rule then reports `unknown`, as the issue wants, with an error that names the declaration, and no operator can turn it into an allow.
- Rejected: a marked `unknown` that every operator, builtin, lambda result and literal has to propagate. Each place that forgets it fails open.
- Rejected: making the operators above give `unknown` for any `unknown`. That changes the language for facts and imports too, so it needs its own issue.
- Cost: `data x or is_admin` fails where `is_admin or data x` can still be true.

### 13:53 - Implement the store
- One immutable snapshot behind an atomic pointer. A decision pins the snapshot and a time in its `context.Context`, which already reaches every rule, import, derive and lambda of the decision.
- The memo cache of `f(x)!` outlives a decision, so its key now includes the snapshot and how many of its values are stale. Module calls keep their key, since they cannot read data. A cache entry also keeps what it read, or a hit would leave the read out of the trace.
- The version of a default is the SHA-256 of its file. The issue says "the pack digest", but packs have no digest yet, and the file's changes only when the data does.
- The versions read are a `data` list on the root trace node and cover derive bodies, whose own trace nodes are dropped today.
- A stale value makes `/health/deep` unhealthy, as a missing one does: rules that read it fail either way.
- A fact default that reads data which is not ready is a 503. Without that it was reported as the caller's mistake, a 400.
- `Deliver` has no caller in the engine until the port layer. It is here because the pinning, staleness and type rules of this layer cannot be tested without it.
- `serve` no longer refuses to start without a value; it warns. `exec` and `bench` still refuse.

### 14:01 - Review round 1
- No path to mixed versions or to an allow from data that is not ready. Fixed three warnings:
  - A decision that waited on another's memoized call and got its error lost its reads from the trace. The error now carries them.
  - A missing required fact and a default that reads data which is not ready gave 400 or 503 depending on map order. Supplied facts are now checked before any default.
    - The tester found the same for a supplied fact of the wrong type, since types are checked after the defaults. They are now checked before a default's "not ready" is reported.
  - An older delivery could replace a newer one from the same bind. It is dropped.
- Only a derive call's memo key includes the data now: `!` refuses a call through a let, so nothing else it accepts can read data.
- Left for #176: the issue keeps the store by bind so that it survives a reload. This one belongs to the executor and is keyed by the pack's declarations, because there is no reload yet.

### 14:12 - Review round 2
- A delivery time in the future counts as now. Otherwise a source with a fast clock kept its value past `max_age` and its next deliveries were dropped as old.
- Fact defaults run in source order. They ran in map order before this branch, so a default that reads a later fact's default failed at random; it now always fails.

### 14:14 - Approved
- Review round 3 approved the code. `make test`, `make lint`, `make docs-graph` and the race run on ast, parser, format, index, loader, runtime, cmd and api pass.
- Open for the user: a read of data that is not ready fails the rule, where the issue says it gives `unknown`.

### 2026-12-29 14:21 - Reads wait for a running fetch
- Decided by the user: a read of data that is not ready halts until the data is available or the attempt to fetch it has failed, and a failed load fails the rule. This settles the open point above.
- Decided by the user: loads are single-flight unless something says otherwise. `Fetch` runs one load per bind at a time, and a call made during it shares its result. The issue allows a declaration in one bind only, so this is one load per declaration too. Nothing needs the exception yet, so there is no option for it.
- With no fetch running nothing is coming, so the read fails at once, which is every case until the port layer exists. The evaluation deadline bounds the wait.
- A value that arrives during a decision becomes that decision's version of the declaration for all of its rules. Data that was ready at the start keeps its pinned version.
- A decision that started with any declaration not ready bypasses the memo cache: its key would not say which value the call saw. The stale count in the key is gone with it.
- To settle in the push layer: a push bind has no attempt that can fail, so whether its reads wait for the first write or fail at once is open.

### 14:26 - Review of the waiting
- A read waits for the running fetch once. It looped before, so a source that retried at once kept it waiting through failure after failure, against the user's decision that a failed load fails.
- The first read of late data settles every declaration that has become ready, so two declarations of one delivery cannot come from different ones.
- Accepted: a declaration that was ready at the start keeps its pinned version while a stale one of the same bind gets a newer one. Refreshing the first would break "a decision pins what it has when it starts".
- A panic in a load becomes its error. A supplied fact of the wrong type is reported before any wait.
- With `--eval-timeout 0` there is no deadline, so a wait ends only with the load or the caller. The port layer must put a time limit on every load.
- Also for the port layer: reject a declaration in two binds, and keep URLs and tokens out of load errors.

### 14:37 - Waiting approved
- The review approved it, and `make test`, `make lint`, `make docs-graph` and the race run on the eight packages pass.
- A direct `Deliver` does not wake a read that waits for a running `Fetch` of the same declaration. That needs a declaration fed by both a pull and a push, which the issue's one bind per declaration rules out. The push layer has to add the wakeup if it changes that.
