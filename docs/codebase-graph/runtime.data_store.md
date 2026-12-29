---
id: runtime.data_store
type: Module / File
language: Go
file_path: runtime/data_store.go
tags: pack-data, versioning, snapshot, staleness, readiness, concurrency
---

# Node: runtime.DataStore (Versioned Data)

## 1. Architectural Role & Intent
Holds the current value of every data declaration (#339). A delivery publishes a new immutable snapshot, and a decision pins one snapshot and one time when it starts, so all of its rules, imported policies and derive bodies see the same data however long it runs.

## 2. Graph Edges (Strict Relational Data)

| Source (Subject) | Relationship (Predicate) | Target (Object) | Context / Data Payload Flow |
| :--- | :--- | :--- | :--- |
| `runtime.data_store` | `READS_FROM` | [[index.data]] | `AllData` and `MaxAge`. |
| `runtime.data_store` | `CALLS` | [[runtime.data]] | `checkDataValue` for each delivered value. |
| [[runtime.executor]] | `CALLS` | [[runtime.data_store]] | Pins, and writes the versions read into the trace. |
| [[runtime.data]] | `READS_FROM` | [[runtime.data_store]] | The pinned version of a declaration. |
| [[runtime.eval_call]] | `READS_FROM` | [[runtime.data_store]] | The pin's memo key. |
| [[ports]] | `CALLS` | [[runtime.data_store]] | `Fetch` for every load of a bind. |
| [[api.health]] | `READS_FROM` | [[runtime.data_store]] | `Status`. |

## 3. Interface Contracts & Public Surface

- **Signature:** `(*DataStore).Deliver(ctx, DataDelivery{Bind, Version, At, Values, Fixed, AllOrNothing, Unchanged}) -> error`
  - **Behavior:** Checks each value, by FQN, against its declaration's type and publishes those that pass in one snapshot. A declaration whose value fails keeps its last version. The error names every failure. A value older (`At`) than the one its bind delivered before is dropped without an error; a time in the future counts as now, a delivery without a time is refused, and a cancelled one publishes nothing. `Unchanged` confirms the values the bind delivered as `Version`: only their time moves, so typed lets and memoized calls stay cached. `Fixed` values need no time and never go stale. With `AllOrNothing`, which pushed data uses, one failure keeps every value back.
  - **Side Effects:** Replaces the current snapshot. Decisions already running keep theirs.

- **Signature:** `(*DataStore).Status() -> []DataStatus`
  - **Behavior:** `Name`, `Bind`, `Version`, `Ready` and `Problem` per declaration, sorted by name.

- **Signature:** `(*DataStore).Fetch(ctx, bind, names, load) -> error`
  - **Behavior:** Runs `load` and delivers what it returns. One load per bind runs at a time: a call made during one waits for it and returns its result. A read of a named declaration that is not ready waits for the load, no longer than the evaluation deadline, and then uses the value or fails. It does not wait for a second attempt. A panic in `load` becomes its error. `ctx` must be the engine's. The waiting rule's error says only that the load failed, because clients see it; the caller logs the reason.

- **Signature:** `ErrDataNotReady`
  - **Behavior:** Fails the rule that reads a declaration with no value, or with one older than its `max_age`, when no fetch is running or the one it waited for failed. `ErrorStatus` maps it to 503.

## 4. Operational Context & Gotchas
- **Statefulness:** One atomic pointer to the current snapshot. Deliveries are serialized by a mutex; readers take no lock.
- **Performance/Scale Notes:** A delivery copies the map of versions, not the values.
- **Dependencies Risk:**
  - **A declaration that was not ready at the pin is settled once.** At the first such read, every declaration that has become ready gets its version for the rest of the decision (`dataPin.settle`). Such a decision bypasses the memo cache, whose key could not describe it, so one declaration that never gets a value makes every memoized derive run each time.
  - **Versions of one bind can still differ within a decision** when one of its declarations was ready at the start and another had gone stale: the first keeps its pinned version.
  - **A read that is not ready is an error, not `unknown`.** The language answers `x not in unknown`, `unknown != x` and `default true when unknown` with true, so a deny list that has not arrived would allow everyone. The failed rule reports `unknown`.
  - **The pin travels in the `context.Context`,** as does the set of reads. Code that evaluates policy under a fresh context would lose both.
  - **`max_age` counts from `DataDelivery.At`** and never applies to a bundled default.
  - **`dataSnapshot.seq` is the memo key,** so it may stay the same only while every value does.
