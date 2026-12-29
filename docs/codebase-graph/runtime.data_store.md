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
| [[api.health]] | `READS_FROM` | [[runtime.data_store]] | `Status`. |

## 3. Interface Contracts & Public Surface

- **Signature:** `(*DataStore).Deliver(ctx, DataDelivery{Bind, Version, At, Values}) -> error`
  - **Behavior:** Checks each value, by FQN, against its declaration's type and publishes those that pass in one snapshot. A declaration whose value fails keeps its last version. The error names every failure.
  - **Side Effects:** Replaces the current snapshot. Decisions already running keep theirs.

- **Signature:** `(*DataStore).Status() -> []DataStatus`
  - **Behavior:** `Name`, `Bind`, `Version`, `Ready` and `Problem` per declaration, sorted by name.

- **Signature:** `ErrDataNotReady`
  - **Behavior:** Fails the rule that reads a declaration with no value, or with one older than its `max_age`. `ErrorStatus` maps it to 503.

## 4. Operational Context & Gotchas
- **Statefulness:** One atomic pointer to the current snapshot. Deliveries are serialized by a mutex; readers take no lock.
- **Performance/Scale Notes:** A delivery copies the map of versions, not the values.
- **Dependencies Risk:**
  - **A read that is not ready is an error, not `unknown`.** The language answers `x not in unknown`, `unknown != x` and `default true when unknown` with true, so a deny list that has not arrived would allow everyone. The failed rule reports `unknown`.
  - **The pin travels in the `context.Context`,** as does the set of reads. Code that evaluates policy under a fresh context would lose both.
  - **`max_age` counts from `DataDelivery.At`** and never applies to a bundled default.
  - **Nothing in the engine calls `Deliver` yet.** The ports and push layers of #339 do.
