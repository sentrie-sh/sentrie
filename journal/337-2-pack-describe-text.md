# 337-2-pack-describe-text

## Binaek Sarkar (binaek89@gmail.com)

### 2026-12-28 11:25 - Cut the text format from the first layer
- Second layer of the #337 stack, cut from `337-1-pack-describe`. The code was written there first and moved here to keep each PR near the 800-line guide.
- `cmd/pack_describe_text.go` renders the document model of layer 1, so the two formats cannot disagree. `text` becomes the default `--format`, as #337 specifies.
- Decision: free text from the manifest and policy metadata goes through `printable`, which escapes control and other non-printing characters. #337 names reviewing third-party packs as a use, so a pack must not be able to send terminal escape sequences or forge a line of the report.
- Exported rules appear only under `exports`; `rules` lists the internal ones, so no rule is listed twice.

### 11:50 - Test agent pass and fix
- The test agent added `TestPackDescribeTextEscapesEveryFreeTextValue` and found that type text skipped the escaping: a constraint such as `@one_of("<ESC>[2J")` reached the terminal raw, because the formatter prints string arguments as written.
- Fix: `printable` now runs once on each finished line instead of on chosen values, so a value added later cannot be missed. This supersedes the per-value escaping in the first entry.
- `sentrie fmt` is unchanged: it must keep the source text as it is.
- _Model: claude-opus-5-6, subagents: 1x sonnet_

### 12:20 - Review findings
- The text now lists the pack's authors, which matter when reviewing someone else's pack. `metadata` and the summary counts stay JSON only.
- A backslash is not escaped, so pack text can look like an escape. Kept, and noted in the code: it is harmless, and escaping it would garble regex constraints.
- _Model: claude-opus-5-6, subagents: 1x opus_

### 12:55 - Restack and approval
- Restacked on layer 1 after its undeclared manifest fields became `null`; the text omits them as before.
- The reviewer approved both layers in the third round. The layer's commits were then collapsed into one, because the restack left some that did not build on their own.
- _Model: claude-opus-5-6, subagents: 1x opus (continued)_

### 11:31 - Follow the `data` contract change in layer 1
- Restacked on layer 1, which reshaped `data` for #339. Pack data now prints as `roles (default data/roles.json)`: with a type possible later, `roles: <path>` would read as a type.
- The change is folded into the layer's one commit, because the restacked commit did not build without it.
