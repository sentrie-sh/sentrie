# Journal: 364-decision-http-answers

## Binaek Sarkar (binaek89@gmail.com)

### 2026-12-31 16:13 - Pickup
- The three wrong answers came up in sentrie-sh/website#122, where every documented answer was compared with a real server. All three reproduce on `main` (02e1086) with `sentrie serve`.
- The 404 is decided in `handleDecision`, not in `runtime.ErrorStatus`. A rule that imports an unexported rule fails with the same `NotExportedError`, and there the URL is right and the pack is wrong. A probe pack with such an import answers 500 today and keeps doing so.
- The wildcard origin stays (#315). A `text/plain` POST from any origin is answered today without a preflight, so a working preflight does not make decisions readable to anyone new.
- #363 changes how `handle_decision.go` reads the body and is not merged, so this branch is based on `main` and the change to that file is kept small.
- Found on the way, not part of this: importing a rule that does not exist crashes `validate` and `serve` with a nil pointer in `detectRuleCycle`.

### 16:22 - Fix
- The decision route has no method in its pattern now, so `handleDecision` answers the preflight and a wrong method with the code it already had. The method check moved in front of the path check: the graph node had recorded that a preflight for an empty path would get a 400.
- `Allow` is `POST, OPTIONS`, because the endpoint answers `OPTIONS` now. The mux sent `POST` alone.
- The rule is looked up right after the path is resolved, next to the 404 for an unknown policy and before the body is read. The message is that of a rule that does not exist, for an unexported one too.
- `GET /decision`, without a trailing slash, is redirected to `/decision/` now, as a `POST` always was.

### 16:35 - Tests and a check in a browser
- The tests go through `routes()`. Against `main`'s `http.go` and `handle_decision.go` the three for the wrong answers fail. With the 404 moved into `ErrorStatus`, the import test fails.
- `make test`, `make lint`, `make docs-graph` and the race run for `api`, `index` and `cmd` pass.
- In a browser, a page on another port can send JSON with `Sentrie-Timeout` to the new build and read the answer. Against `main` the same `fetch` fails.
- Problem documents never contain the `timestamp` that the documentation promises: `ProblemDetails.MarshalJSON` has a pointer receiver and `writeErrorResponse` encodes a value. Left out, because it changes every error answer. It gets its own issue.
- _Model: claude-opus-5-6, subagents: 1x sonnet (~106k tokens)_
