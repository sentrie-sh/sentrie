# 339-6-push-port

## Binaek Sarkar (binaek89@gmail.com)

### 2026-12-29 15:32 - Push data into a running serve
- Sixth branch of the stack for #339, cut from `339-5-data-file` (#356). It is layer 4 of the issue's plan.
- `adapter = "push"` makes a port that receives data. Writers send `PUT /data/<bind>`, `PATCH /data/<bind>` and `DELETE /data/<bind>/<key>` to a listener of its own.
- Decided with the user: a read before the first push fails at once (503), unless there is a default. Nothing is loading, so there is nothing to wait for. `exec` and `bench` treat a push bind as one that did not load.
- Decisions:
  - `PATCH` and `DELETE` before the first `PUT` are refused with 409. The issue has them build an incomplete dataset, in which a missing key reads as `unknown`. But `x not in unknown` is true in the language, so an incomplete deny list would let everyone through. Refusing them means that a rule sees a whole dataset or none.
  - A write is all or nothing: if one declaration rejects the value, none takes it. A loaded dataset differs, since there nobody waits for the answer.
  - `PATCH` sets top-level keys, and `null` is a value like any other. It is not JSON Merge Patch, where a key could not be set to `null`.
  - `auth` is required on a push port.
  - The listener is `--data-listen` and `--data-port`, and opens only when a bind uses a push port.
  - The version is a sequence number per bind, as in the issue. It starts again at 1 when `serve` restarts, as the data does.
