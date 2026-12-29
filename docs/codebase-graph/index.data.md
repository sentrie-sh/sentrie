---
id: index.data
type: Module / File
language: Go
file_path: index/data.go
tags: validation, pack-data, declaration, export, namespace
---

# Node: index.Data (Data Declarations)

## 1. Architectural Role & Intent
Indexes the namespace-level `data` declarations (#339) and resolves the `data <name>` reads that name them. A declaration shares its namespace's name space with policies, shapes, derives and child namespaces, and is visible to other namespaces only through `export data`, as shapes and derives are. The runtime uses the same lookup, and both start from the namespace the read is written in.

## 2. Graph Edges (Strict Relational Data)

| Source (Subject) | Relationship (Predicate) | Target (Object) | Context / Data Payload Flow |
| :--- | :--- | :--- | :--- |
| `index.data` | `MUTATES` | [[index.namespace]] | Fills `Namespace.Data` and `Namespace.DataExports`. |
| `index.data` | `READS_FROM` | [[pack]] | `PackFile.DataValues` must hold every declared default file. |
| `index.data` | `CALLS` | [[index.builtin_check]] | `forEachScopedExpr` finds every read with its scope. |
| [[index.index]] | `CALLS` | [[index.data]] | `AddProgram` registers declarations and exports. |
| [[index.validate]] | `CALLS` | [[index.data]] | `checkData` runs after the import `with` check. |
| [[index.builtin_kind]] | `CALLS` | [[index.data]] | `LookupData` gives a read the declared type's kind. |
| [[runtime.data]] | `CALLS` | [[index.data]] | `LookupData` per read. |
| [[cmd.pack_describe]] | `CALLS` | [[index.data]] | `AllData` and `DataReads`. |

## 3. Interface Contracts & Public Surface

- **Signature:** `Data` struct - `{ Name, FQN, Namespace, Statement, MaxAge }`, with `TypeScope()`, `DefaultFile()`, `Exported()`
  - **Behavior:** `TypeScope` is a policy that holds only the declaring namespace, so the declared type's shapes resolve there whoever reads the data. `DefaultFile` is the cleaned path that keys `PackFile.DataValues`, or `""`.

- **Signature:** `(*Index).LookupData(from: *Namespace, ref: *ast.FQN) -> (*Data, error)`
  - **Behavior:** A bare name resolves in `from` only, never in a parent. A qualified name resolves in the namespace it names, which must export the declaration unless it is `from`.
  - **Exceptions:** `data '<name>' not found at <span>`, with a hint about parentheses when the first segment is itself a declaration (`data total / n`); `data '<name>' not exported at <span>`. Both wrap `xerr.ErrIndex`.

- **Signature:** `(*Index).DataReads(ctx) -> ([]DataRead, error)`
  - **Behavior:** Every read in source order, with the policy or derive it is written in and the let whose whole value it is. All unresolved reads are reported together.

- **Signature:** `(*Index).checkData(ctx) -> error`
  - **Behavior:** Every read resolves, every `export data` names a declaration (in any file of the namespace, in any order), and every default file was loaded.

## 4. Operational Context & Gotchas
- **Statefulness:** The declarations are immutable after indexing.
- **Dependencies Risk:**
  - **The value is not checked against its type here.** That needs the runtime type checker and happens once per executor in [[runtime.data]].
  - **A declaration without a default is valid.** The deployment supplies its value. `exec` and `bench` refuse to start when it has no bind in the [[runfile]] either ([[cmd]], `loadDataOnce`); `serve` starts and reports it as not ready.
  - **`max_age` is parsed here and applied by [[runtime.data_store]]** to values that come from outside the pack. A bundled default never goes stale.
