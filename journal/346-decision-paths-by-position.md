# 346-decision-paths-by-position

## Binaek Sarkar (binaek89@gmail.com)

### 2026-12-29 11:08 - Pick up issue #346
- Raised while planning #337, and picked up beside its stack: `pack describe` prints rule FQNs that `exec` and `POST /decision/` cannot always reach.
- Branched from `main` (02e1086) rather than stacked. It needs nothing from #337, and it changes what existing callers get for a path with extra segments, so it is reviewed on its own.
- The design is the one in the issue: two readings by position, policy path first, then rule path. At most one can match, because the index rejects a namespace and a policy with the same path. That claim is to be pinned by a test first.
- The website (`next`) already documents `/decision/{namespace}/{policy}[/{rule}]`, so no docs PR is needed.
