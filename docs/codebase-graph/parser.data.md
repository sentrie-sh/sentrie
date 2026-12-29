---
id: parser.data
type: Function / Endpoint
language: Go
file_path: parser/data.go
tags: declaration, expression, pack-data, contextual-keyword
---

# Node: parser.parseDataStatement / parseDataExpression (Data Syntax)

## 1. Architectural Role & Intent
Parses the namespace-level declaration `data <ident> [':' <type>] ['default' <string>] ['max_age' <string>]`, its export `export data <ident>`, and the expression `data <name>` that reads one (#339). `data` and `max_age` are **contextual words**, not lexer keywords, so facts, lets, fields and parameters may still use them as names.

## 2. Graph Edges (Strict Relational Data)

| Source (Subject) | Relationship (Predicate) | Target (Object) | Context / Data Payload Flow |
| :--- | :--- | :--- | :--- |
| `parser.data` | `CALLS` | [[parser.typeref]] | Parses the optional declared type. |
| `parser.data` | `CALLS` | [[parser.parser]] | Uses `advance`, `advanceExpected`, `peek`, `errorf`. |
| `parser.data` | `CALLS` | [[ast]] | Emits `DataStatement`, `ExportDataStatement` and `DataExpression`. |
| [[parser.statement]] | `CALLS` | [[parser.data]] | `parseStatement` dispatches here when the head is the word `data`. |
| [[parser.export_shape]] | `CALLS` | [[parser.data]] | `export data`. |
| [[parser.primary]] | `CALLS` | [[parser.data]] | `parseIdentifier` dispatches here when an identifier follows the word `data`. |
| [[parser.policy]] | `CALLS` | [[parser.data]] | Rejects the policy-level declaration of #169 with a pointer to the new form. |

## 3. Interface Contracts & Public Surface

- **Signature:** `parseDataStatement(ctx, p) -> ast.Statement`
  - **Behavior:** The clauses are optional and come in one order, `default` then `max_age`. Each takes a string.
  - **Exceptions:** Returns `nil` for a missing name, a failed type, a clause without a string, or `default` after `max_age`.

- **Signature:** `parseDataExpression(ctx, p) -> ast.Expression`
  - **Behavior:** Reads `/` as part of the name when an identifier or a name-only keyword follows it. `data total / n` therefore names `total/n`, and dividing by a name needs `(data total) / n`; `data total / 2` divides. [[format]] prints the parentheses.

## 4. Operational Context & Gotchas
- **Statefulness:** Stateless.
- **Dependencies Risk:**
  - **Contextual, not reserved.** The grammar never puts two identifiers side by side, so claiming them changes no program it accepts. The parser is looser: it takes a list or an argument list without its commas, so `[data x]` was two elements and is now one read.
  - **Nothing here resolves the name.** That is [[index.data]].
