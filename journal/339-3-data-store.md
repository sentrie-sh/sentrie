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
