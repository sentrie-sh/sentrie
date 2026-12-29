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
