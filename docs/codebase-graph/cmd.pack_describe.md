---
id: cmd.pack_describe
type: Module / File
language: Go
file_path: cmd/pack_describe.go
tags: cli, introspection, describe, json-schema
---

# Node: cmd.pack_describe (Pack Description Document)

## 1. Architectural Role & Intent
Turns a validated index into the document `sentrie pack describe` prints: what a pack is, what it requires, and what every namespace and policy declares. The Go structs here are the document model; `cmd/pack_describe_text.go` renders the same model as text, so the two formats cannot disagree. `cmd/pack_describe_item.go` finds one item by FQN and describes it with the same `describer`, so its entry is the one the whole-pack document holds. The JSON form is a public contract, published as `cmd/pack_describe.schema.json`.

## 2. Graph Edges (Strict Relational Data)

| Source (Subject) | Relationship (Predicate) | Target (Object) | Context / Data Payload Flow |
| :--- | :--- | :--- | :--- |
| [[cmd]] | `CALLS` | `cmd.pack_describe` | `packDescribeCmd` passes the index `validatePack` returned. |
| `cmd.pack_describe` | `READS_FROM` | [[index.index]] | Walks `Namespaces`, `Programs` and `Pack`; uses `ResolveWithBase` for a shape's base and `ImportTarget` for an import's policy. |
| `cmd.pack_describe` | `READS_FROM` | [[index.shape]] | Reads fields after hydration, so composed fields are present and `DeclaredIn` names their origin. |
| `cmd.pack_describe` | `CALLS` | [[index.references]] | `referenced_by` of an item, and what a rule reads. |
| `cmd.pack_describe` | `CALLS` | [[format]] | `TypeRef` and `Expression` print types and constraint arguments as source text; `Statement` prints an item's declaration for the text format. |
| `cmd.pack_describe` | `READS_FROM` | [[pack]] | Manifest identity, engine constraint, permissions, metadata and data paths. |

## 3. Interface Contracts & Public Surface

- **Signature:** `describePack(idx *index.Index) -> (*packDescription, error)`
  - **Behavior:** Builds the document. `idx` must have passed `Validate`. Collections are sorted by name, except derive parameters, policy tags and export attachments, which keep source order; the schema states how data entries and their reads break ties. Paths are relative to the pack root with forward slashes.
  - **Side Effects:** None.
  - **Exceptions:** A type or expression the formatter cannot print; a source file outside the pack root.

- **Signature:** `describeItem(ctx, idx *index.Index, fqn, kind string) -> (*itemDescription, error)`
  - **Behavior:** Reads the FQN by position: the whole path as a namespace, the last segment as a namespace's policy, shape or derive, or as a policy's rule, shape or derive. The document wraps the item's entry with its kind, a namespace's direct `children`, a rule's `attachments` and `reads`, and `referenced_by`. `reads` follows the policy's lets but not other rules, and holds the policy's own entries. `referenced_by` attributes a policy's facts, lets and data to the policy; for a namespace or policy it holds the references from outside it to something it holds.
  - **Side Effects:** None. The text format reads the item's source file when it prints the declaration.
  - **Exceptions:** An FQN with an empty segment; one that names nothing, with the longest part that resolves and what that holds; one that names several items, unless `kind` picks one; a `kind` none of them has.

- **Signature:** `writePackText(w, doc)` / `writeItemText(w, doc)` / `writeDescriptionJSON(w, doc) -> error`
  - **Behavior:** Print a document. JSON is indented, and does not escape `<`, `>` and `&`.
  - **Side Effects:** Writes to `w`.
  - **Exceptions:** Write errors.

## 4. Operational Context & Gotchas
- **Statefulness:** None; a `describer` lives for one call.
- **Performance/Scale Notes:** Linear in the size of the index, plus one scan of the pack's files per namespace.
- **Dependencies Risk:**
  - **The output must be identical on every machine.** No absolute path, timestamp or build information may enter the document.
  - **The schema describes two documents.** Its root is a `oneOf` of `pack_document` and `item_document`; only the latter has a `kind`. The entry of an unknown kind is accepted, so a kind added later does not fail an older copy of the schema.
  - **`describe_version` changes only for a breaking change.** The published schema leaves objects open so a new field is not breaking; the tests close them, so a field missing from the schema fails there.
  - **`null` means absent.** A missing value is a null, never a missing key. The one exception is a shape, which has either `alias_of` or `with`, `open` and `fields`.
  - **An FQN alone does not identify an item.** A policy's shape and rule may share one, and so may a namespace `a/b/c` and a rule `c` of policy `a/b`, so consumers key by kind and FQN.
  - **Text output shows an untrusted pack.** Every line goes through `printable` as it is written, which escapes control characters, so a pack cannot send escape sequences to the terminal or forge a line of the report. The lines of a declaration keep their tabs and trailing spaces, which belong to a heredoc's value.
  - **`constraints` lists only a field's own constraints.** Those on a union member or an element type appear only inside `type`.
  - **`data` is one flat list, shaped for #339 as well as for the manifest's `[data]` table.** A manifest entry has a null `fqn`, `type`, `max_age` and `location`. A namespace-level declaration fills them in the same list, beside manifest entries or without them, and a policy's read then names it in `target`. A read is listed under the item it is written in, so a derive's read appears only in `read_by`. `TestPackDescribeSchemaFitsDeclaredData` holds the schema to that.
