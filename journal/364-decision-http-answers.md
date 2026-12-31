# Journal: 364-decision-http-answers

## Binaek Sarkar (binaek89@gmail.com)

### 2026-12-31 16:13 - Pickup
- The three wrong answers came up in sentrie-sh/website#122, where every documented answer was compared with a real server. All three reproduce on `main` (02e1086) with `sentrie serve`.
- The 404 is decided in `handleDecision`, not in `runtime.ErrorStatus`. A rule that imports an unexported rule fails with the same `NotExportedError`, and there the URL is right and the pack is wrong. A probe pack with such an import answers 500 today and keeps doing so.
- The wildcard origin stays (#315). A `text/plain` POST from any origin is answered today without a preflight, so a working preflight does not make decisions readable to anyone new.
- #363 changes how `handle_decision.go` reads the body and is not merged, so this branch is based on `main` and the change to that file is kept small.
- Found on the way, not part of this: importing a rule that does not exist crashes `validate` and `serve` with a nil pointer in `detectRuleCycle`.

### 16:14 - Fix
- The decision route has no method in its pattern now, so `handleDecision` answers the preflight and a wrong method with the code it already had. The method check moved in front of the path check: the graph node had recorded that a preflight for an empty path would get a 400.
- `Allow` is `POST, OPTIONS`, because the endpoint answers `OPTIONS` now. The mux sent `POST` alone.
- The rule is looked up right after the path is resolved, next to the 404 for an unknown policy and before the body is read. The message is that of a rule that does not exist, for an unexported one too.
- `GET /decision`, without a trailing slash, is redirected to `/decision/` now, as a `POST` always was.

### 16:16 - Tests and a check in a browser
- The tests go through `routes()`. Against `main`'s `http.go` and `handle_decision.go` the three for the wrong answers fail. With the 404 moved into `ErrorStatus`, the import test fails.
- `make test`, `make lint`, `make docs-graph` and the race run for `api`, `index` and `cmd` pass.
- In a browser, a page on another port can send JSON with `Sentrie-Timeout` to the new build and read the answer. Against `main` the same `fetch` fails.
- Problem documents never contain the `timestamp` that the documentation promises: `ProblemDetails.MarshalJSON` has a pointer receiver and `writeErrorResponse` encodes a value. Left out, because it changes every error answer. It gets its own issue.
- _Model: claude-opus-5-6, subagents: 1x sonnet (~106k tokens)_

### 16:18 - Review
- No finding in the code. The reviewer compared 105 requests between builds of `main` and this branch.
- Two behaviour changes were missing from the PR text and the issue: a body over the limit sent to an unknown rule is a 404 now and was a 413, and `/decision` without a trailing slash redirects every method, not only `GET`.
- The `xerr` node said that the endpoint never tells an unexported rule from a missing one. That holds only for the rule named in the request. An import still reports it, in a 500.
- The times of the two entries before this one were guesses and lay in the future. They are the commit times now.
- _Model: claude-opus-5-6, subagents: 1x opus_
