# 337-3-pack-describe-item

## Binaek Sarkar (binaek89@gmail.com)

### 2026-12-28 11:55 - Pick up layer 3 of #337
- Third layer of the stack, cut from `337-2-pack-describe-text`. The user approved the JSON contract of layer 1 before this layer started.
- Scope: `sentrie pack describe <fqn>` for a namespace, policy, rule, shape or derive; `--kind` for an ambiguous path; errors for a path that does not resolve; argument parsing with flags after the FQN.
- Left for layer 4: `referenced_by`, and what a rule reads.

### 11:59 - Implement describing one item
- `cmd/pack_describe_item.go` reads the FQN by position over the index and fills the document with the same `describer` methods the whole-pack walk uses (`shape`, `derive`, `rule` and `exports` were split out of loops for that). A test compares every entry of the fixture pack with its whole-pack entry.
- Decision: the item document holds the entry under `item`, beside `kind`, `fqn`, `children` and `attachments`, rather than merging them into one object. The entry stays equal to the whole-pack one, and the wrapper's `fqn` cannot clash with the entry's. `children` is null for anything but a namespace, and `attachments` for anything but a rule.
- Decision: one schema file for both documents, as a `oneOf` at the root. The whole-pack part is what the user approved, moved to `definitions/pack_document` unchanged.
- Decision: `kind` is a plain string in the schema, as `uses.kind` is, so a kind added by #339 does not fail an older copy.
- Decision: text output of a namespace has no declaration at the end. A namespace has no body, and it may span several files.
- An FQN that does not resolve lists what its longest resolving part holds: a policy's members when that part is a policy, which #337 leaves open.
- The word after `--skip-engine-check` is checked before the flags are bound. Otherwise `--skip-engine-check a/b` fails inside cling with a parse error about booleans.

### 11:59 - `sentrie fmt` could not print a `data` declaration
- Found because the text format prints a policy's declaration: the formatter had no case for `ast.DataStatement` (#169), so `sentrie fmt` failed on every file with one. It is fixed here in its own commit, because this layer does not work without it.

### 12:02 - Test and review passes
- The test agent extended three tests to items and added one for declarations in a CRLF file with a heredoc, each proved to fail under a matching break. It found that a tab in a heredoc printed as an escape in the declaration.
- The reviewer approved. Taken: the schema now says per kind whether `children` and `attachments` are null, instead of only describing it; user input in errors is quoted; a declaration keeps the trailing spaces of a heredoc; `rejectArguments` lost the parameters only `pack describe` needed; three small simplifications.
- Decision: declaration lines keep tabs, which cannot forge a line or move the cursor up. Every other control character is still escaped there.
- Seen but not part of this layer: a source file that starts with a UTF-8 byte order mark does not parse.
- _Model: claude-opus-5-6, subagents: 1x sonnet, 1x opus_
