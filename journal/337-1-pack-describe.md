# 337-1-pack-describe

## Binaek Sarkar (binaek89@gmail.com)

### 2026-12-28 10:32 - Pick up issue #337
- Before pickup, #337 was reviewed against `main` (02e1086) and revised: `contribute` references dropped (#345 removed the statement), policy-local shapes and derives added, `[data]` type validation added to the pipeline, `--skip-engine-check` and `--kind` added.
- #346 was raised separately: `ResolveSegments` should read a decision path by position. Decided with the user that the index must not reject packs to work around the resolver; `describe` handles its own ambiguity with `--kind`.
- Planned as a stack, because the whole issue is over 800 hand-written lines:
  1. `337-1-pack-describe`: the `pack` group and `pack describe` for the whole pack (model, JSON, schema, text).
  2. One item by FQN, with `--kind`, not-found and ambiguity errors.
  3. `referenced_by`, and what a rule reads.
- Deviation from the issue workflow: the pickup push and draft PR could not be made first. The session had no push access to the repository, so the work is held as a patch.

### 10:45 - Implement `sentrie pack describe` for the whole pack
- `cmd/pack.go` holds the `pack` group and the command, `cmd/pack_describe.go` the document model and the index walk, `cmd/pack_describe_text.go` the text form of the same model, `cmd/pack_describe.schema.json` the published schema.
- Decision: the body of `validateCmd` moved into `validatePack`, and both commands call it. `describe` then cannot accept a pack `validate` rejects, `[data]` type mismatches included.
- Decision: `resolveWithBase` and `importTarget` are exported from `index` rather than reimplemented in `cmd`, so a described base or import target is the one validation used.
- Decision: `packPermissions` in `cmd/warnings.go` is the one list of permission kinds and whether each is enforced. The existing warning reads it too.
- Decision: the published schema leaves objects open, since adding a field is not breaking. The test closes every object, so an undocumented field still fails.
- Additions beyond the issue text: every item carries its `fqn`, because consumers key by kind and FQN; and the text output escapes control characters, because its purpose includes reviewing packs from other people.
- `constraints` on a field lists only the field's own. A union member's or element type's constraints appear in `type` alone, since a flat list could not say which part they belong to.
- Until the next layer adds the FQN argument, a positional is rejected with a message that says so.

### 10:55 - Checks
- Each of these was broken on purpose and the matching test failed: relative paths, file sorting, the `[data]` type check, control character escaping, schema coverage, and warnings kept off stdout.
- `make docs-graph`, `golangci-lint` and `go test -race` on `index` and `format` are clean. `make test` has three failures, in `cmd` (two) and `loader` (one), that `main` has as well in a session running as root: they need file permissions to be enforced.
- Not done here: the separate test and reviewer agents of the implement, test and review loop. One session wrote and checked this layer.

### 11:20 - Split the layer and push
- The user installed the GitHub App on the organization, so the branch is pushed and its draft PR opened from here. This supersedes the pickup entry's note that the work is held as a patch.
- The first cut was about 1,100 hand-written lines, over the 800-line guide. The text format moves to its own layer, `337-2-pack-describe-text`. This layer prints JSON only, and `--format` accepts only `json` until then.
- The stack is now: 1. the document as JSON; 2. the text format; 3. one item by FQN with `--kind`; 4. `referenced_by` and what a rule reads.
- The test agent and the reviewer of the implement, test and review loop run after this push, which supersedes the note above that they were not used.

### 11:45 - Test agent pass and fix
- The test agent added `TestPackDescribeResolvesAcrossNamespaces` and `TestPackDescribeEmptyPackMatchesSchema`, each proved to fail under a matching break.
- It found that `use { x } from @foo/bar` was reported as `builtin`. Validation accepts such a module and the runtime then refuses to load it. Decision: `kind` is `unknown` for any library other than `@sentrie` and `@local`, since a reviewer must not read it as a trusted builtin.
- _Model: claude-opus-5-6, subagents: 1x sonnet_

### 12:10 - Review findings
- The reviewer found no bug, and one contract gap: a namespace carried its FQN only as `name`, so code keyed by kind and `fqn` failed on it. It now has `fqn` too.
- Suggestions taken, because the contract is cheapest to change before a release: `declared_in` is always present and `null` for a shape's own field; a pack data declaration names its `alias`, since one policy may read an entry twice; the schema says that enum values may be added, that `engine` and `metadata` are normalised, and where a namespace's `location` points; the schema has an `$id`, which the help text cites; and `rejectArguments` replaces the positional check that `validate` and `describe` each had.
- _Model: claude-opus-5-6, subagents: 1x opus_

### 12:45 - Second review round
- The reviewer found that an undeclared pack `description`, `license` or `repository` was `""` while an undeclared policy `description` was `null`. All are now `null`, since nullability cannot change after a release.
- `uses.kind` is a plain string in the schema, with its values in the description, so an older copy of the schema does not reject a kind added later. This supersedes the earlier note that the schema says enum values may be added.
- _Model: claude-opus-5-6, subagents: 1x opus (continued)_

### 11:30 - Re-sign, and shape `data` for #339
- Both layers were rebased in place to re-sign them, because the first commits carried a key that is not the user's. No tree, author date or message changed.
- The user asked that extending `data` (#339) must not need a schema change. The contract as reviewed would have broken: `data[].path` was required, but #339 removes the manifest `[data]` table; `declarations` and a policy's `data` assumed policy-scoped `data` statements with an alias, which #339 also removes; and a namespace-level declaration had no place.
- Decision: the top-level `data` stays one flat list, and an entry carries `fqn`, `exported`, `type`, `default` (was `path`), `max_age`, `read_by` (was `declarations`) and `location`. What a manifest entry does not have is null. #339 fills the same fields.
- Rejected: a `data` list per namespace, as shapes and derives have. A manifest entry belongs to no namespace, so the top-level list would have been left empty after #339 and could not be removed without a new `describe_version`.
- A reader has a `kind` and an `fqn` instead of `policy`, because #339 lets derives read data. A policy's `data` entry has a `target`, and `alias` may be null, because `data <name>` becomes an expression that need not be bound by a `let`.
- `summary` counts `data`, so that count is not a later addition either.
- `TestPackDescribeSchemaFitsDeclaredData` builds a document as #339 would and validates it with every object closed. It fails against the previous schema.
- This supersedes the `data` part of the "Implement" and "Review findings" entries above.

### 11:34 - Review of the `data` contract
- The times of this entry and the one above come from the local clock and are earlier than the entries before them. The order of the entries is the order of the work.
- Whether #339 keeps or removes the manifest `[data]` table is still being decided. The contract holds both ways: a document may carry manifest entries, namespace-level declarations, or both, and the schema test covers both together. The entry above says #339 removes the table; do not read that as settled.
- The reviewer found that `read_by` was documented as sorted by FQN but followed the namespace walk, so `a/z` came before `a/b/c`. It is sorted now, and `TestPackDescribeOrdersDataReads` fails without the sort.
- A reader has a `location`. A derive has no `data` list of its own, so without it the place where a derive reads data could not be expressed.
- Decision: a read counts only under the item it is written in. A policy's `data` leaves out what its derives read. Stated in the schema, because choosing later would redefine the field.
- Ties are now defined (null first, then location), `default` is cleaned (`./x` prints as `x`), and descriptions no longer say that every entry is read.
- _Model: claude-opus-5-6, subagents: 1x opus_

### 11:35 - #339 keeps its original design, and second review round
- The user decided that #339 stays as first written: the manifest `[data]` table and the policy-scoped `data` declaration are removed when it lands. Authors declare data in code and refer to it by name, detached from how a run fills it. This settles the question the entry above left open. The contract is unchanged by it.
- The reviewer found one untrue sentence: a null `target` was said to identify an entry by name alone, which fails when an entry with an FQN has the same name. It now says the entry has that name and a null `fqn`. The reviewer asked for no further round after that.
- Left for #339, since nothing emits the values yet: the text format printing a read's `target`, and whether an entry with an FQN is exported.
- _Model: claude-opus-5-6, subagents: 1x opus (continued)_

### 10:46 - Tests for the lines Codecov reported on #347
- Codecov listed 9 uncovered lines (patch coverage 97%, informational only). Added tests for the 6 that carry behaviour: a flag value that does not parse is an error, a warning that cannot be written fails validation (permission and nondeterminism), a source path outside the pack root is an error, and `format.Expression` on its own. Each test was checked to fail when the behaviour is broken.
- Left alone: the error returns after `SetPack`, `Close` and `describePack` in the command. No pack or flag reaches them today, and a test would need a seam added only for it.
- _Model: claude-opus-5-6_
