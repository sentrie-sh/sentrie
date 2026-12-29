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

### 15:35 - The push port works against a real serve
- `ports.Receiver` holds the datasets as written, so a key can change later. `api.NewDataAPI` serves them on its own listener and reuses the setup and shutdown of `HTTPAPI`.
- `DataDelivery.AllOrNothing` keeps every value back when one declaration rejects its own.
- The issue asks for a persistent map so that a `PATCH` does not copy the dataset. Left out: checking the types again visits every key anyway, and 400,000 keys take about 0.1s.
- A token with a space or line break, as from a file with a trailing newline, stops `serve` at the start. No request could match it.

### 15:42 - Tests and review of the push port
- A pushed dataset that names a key twice was accepted and lost one of the values, maybe from a deny list. `DecodeDataJSON` now refuses it, which also covers default files and loaded data. Its own commit, since a pack with such a file no longer loads.
- `net/http` reads up to 256 KB of an unread body before it sends an answer, so a client without a token could wait for its 401 until the read timeout. Those refusals now ask to close the connection, and the answer comes at once.
- The log of such a refusal leaves out the bind's name, which anyone can send.
- A body that cannot be read gets a 400. It got a 500.
- Any accepted write renews `max_age` for the whole dataset. Kept, and documented: it shows that the writer is alive, not that each key is recent. Counting per key would need a time for each one.
