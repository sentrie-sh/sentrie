---
id: api
type: System / Package
language: Go
file_path: api/
tags: http, server, decision-endpoint, entrypoint, security
---

# Node: api (HTTP Service Layer)

## 1. Architectural Role & Intent
The network-facing façade over the policy engine. It translates HTTP requests into executor calls and executor results into JSON, and it is the boundary at which Sentrie stops being a library and becomes a service. It holds no policy logic of its own - every decision comes from [[runtime.executor]] - which keeps the layer thin but also means every operational concern (authentication, limits, error mapping) has to be added here deliberately.

## 2. Graph Edges (Strict Relational Data)

| Source (Subject) | Relationship (Predicate) | Target (Object) | Context / Data Payload Flow |
| :--- | :--- | :--- | :--- |
| `api` | `LAYERED_ON` | [[runtime]] | Holds a `runtime.Executor` and calls `ExecPolicy` / `ExecRule`. |
| `api` | `LAYERED_ON` | [[index]] | `executor.Index().ResolveSegments` turns a URL path into namespace, policy, and rule. |
| `api` | `LAYERED_ON` | [[api.middleware]] | Request ID assignment. |
| `api` | `CALLS` | [[index.status]] | The deep health check reads `Index.Status()`. |
| `api` | `READS_FROM` | [[runtime.trace]] | `ExecutorOutput` carries the trace tree, which is serialised into responses. |
| `api` | `CALLS` | [[ports]] | The data listener passes each write to its bind. |
| `api` | `CALLS` | [[loader]] | `DecodeFactsJSON` for the facts of a request. |
| [[cmd]] | `CALLS` | `api` | `serve` constructs the HTTP API and starts it. |

## 3. Interface Contracts & Public Surface

- **Signature:** `NewAPI(executor runtime.Executor) -> *API`
  - **Behavior:** A minimal wrapper holding an executor. Currently has **no methods** - a transport-agnostic entry point that nothing uses; the HTTP path goes through `HTTPAPI` instead.
  - **Side Effects:** None.
  - **Exceptions:** None.

- **Signature:** `NewHTTPAPI(executor runtime.Executor, opts ...HTTPAPIOption) -> *HTTPAPI` and its lifecycle - see [[api.http]]
  - **Behavior:** Routing, listener management, health, and error responses.
  - **Side Effects:** Binds sockets.
  - **Exceptions:** Bind failures.

- **Signature:** `POST /decision/{target...}` - see [[api.handle_decision]]
  - **Behavior:** The only functional endpoint. Body is `{"facts": {...}}`; response is `{"decisions": [...]}` on success, or RFC 9457 Problem Details on evaluation failure. The optional `Sentrie-Timeout` request header (a Go duration, up to `--eval-max-timeout`) chooses the evaluation deadline, and `Sentrie-Timeout-Applied` reports the one used ([#243](https://github.com/sentrie-sh/sentrie/issues/243)).
  - **Side Effects:** Full policy evaluation.
  - **Exceptions:** RFC 9457 Problem Details on the handled error paths.

- **Signature:** `GET /health` and `GET /health/deep` - see [[api.health]]
  - **Behavior:** `/health` returns `{"check_id","status","time"}` with HTTP 200, unconditionally (liveness). `/health/deep` reports the index, executor, JS runtime and pack per component and answers 503 when any is unhealthy (readiness) ([#40](https://github.com/sentrie-sh/sentrie/issues/40)).
  - **Side Effects:** None.
  - **Exceptions:** None.

- **Signature:** `PUT` and `PATCH /data/{bind}`, `DELETE /data/{bind}/{key}` (`api/data.go`)
  - **Behavior:** Served only by the API that `NewDataAPI` makes, on listeners of its own, which serves nothing else. Answers `{"bind","version"}`. The token is checked before the body is read, and a refusal then asks to close the connection: `net/http` would otherwise wait for a small body before it answers.
  - **Side Effects:** Changes the data that later decisions see.
  - **Exceptions:** Problem Details: 401, 404 for a bind that the token cannot write, 413, 400, 409 for keys of a dataset that has none, 422 when a declaration rejects the value.

## 4. Operational Context & Gotchas
- **Statefulness:** `HTTPAPI` owns its listeners and a shared executor. The executor is concurrency-safe by design, so one instance serves all requests and all connections share the loaded modules and the memoization cache; every module call still runs in its own VM.
- **Performance/Scale Notes:** Each decision request carries a deadline (`--eval-timeout`, 10s by default, or the caller's `Sentrie-Timeout` up to `--eval-max-timeout`); the read timeout is fixed at 30 seconds. A caller-chosen deadline lets any client that can reach the port hold an evaluation for up to the ceiling, which is one more reason for [#315](https://github.com/sentrie-sh/sentrie/issues/315). There is **no concurrency limit**, so inbound request concurrency maps directly onto executor concurrency; the per-module limit of 10 live VMs becomes the implicit bottleneck under load, and requests queue on it invisibly.
- **Dependencies Risk:**
  - **No authentication, no authorization on the decision listener, no rate limiting, and wildcard CORS.** Filed as [#315](https://github.com/sentrie-sh/sentrie/issues/315). Request bodies are capped (1 MiB by default, `--http-max-body-bytes`; [#115](https://github.com/sentrie-sh/sentrie/issues/115)). The default bind of `local` is the one thing keeping the out-of-the-box posture safe.
  - **Responses embed the full trace tree**, which contains evaluated fact values. Any caller that can reach the endpoint can read back the data the policy saw.
  - **`API` and `HTTPAPI` are parallel, unrelated types.** The former looks like the intended abstraction and is entirely unused; a reader looking for the service entry point should go to `HTTPAPI`.
  - **`/health` is a liveness probe only.** Use `/health/deep` as the readiness probe; see [[api.health]].
