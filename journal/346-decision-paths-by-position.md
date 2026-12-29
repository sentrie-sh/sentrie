# 346-decision-paths-by-position

## Binaek Sarkar (binaek89@gmail.com)

### 2026-12-29 11:08 - Pick up issue #346
- Raised while planning #337, and picked up beside its stack: `pack describe` prints rule FQNs that `exec` and `POST /decision/` cannot always reach.
- Branched from `main` (02e1086) rather than stacked. It needs nothing from #337, and it changes what existing callers get for a path with extra segments, so it is reviewed on its own.
- The design is the one in the issue: two readings by position, policy path first, then rule path. At most one can match, because the index rejects a namespace and a policy with the same path. That claim is to be pinned by a test first.
- The website (`next`) already documents `/decision/{namespace}/{policy}[/{rule}]`, so no docs PR is needed.

### 11:09 - Resolve by position
- `ResolveSegments` tries `ResolvePolicy` for the policy reading, then for the rule reading. No index or language change.
- The conflict check holds in both load orders, so the readings cannot both match. Pinned by `TestNamespaceAndPolicyWithTheSamePathConflict`.
- Decision: a not-found policy error carries the whole path. With two readings there is no single policy to name, and for `ns/policy/rule/extra` naming `ns/policy` would be false, since it exists.
- Only the two tests the issue named had to change. The new `index`, `exec` and HTTP tests fail against `main`'s `segments.go`.
- The graph node said `runtime` calls the resolver. It is `api`; corrected.

### 11:14 - Test and review
- The reviewer approved. Taken: the conflict check edge in the graph points at `index.namespace`. Declined: running the `exec` and HTTP tests in both load orders, because only the index depends on the order and its test covers both.
- The test agent found no bug. In 1500 random packs none that validates matched both readings. One broken line was not caught, the first step of the prefix walk that chooses the error; a test covers it now.
- _Model: claude-opus-5-6, subagents: 1x opus, 1x sonnet_
