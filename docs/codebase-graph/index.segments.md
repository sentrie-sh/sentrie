---
id: index.segments
type: Function / Endpoint
language: Go
file_path: index/segments.go
tags: path-parsing, disambiguation, cli-entrypoint, resolution
---

# Node: index.ResolveSegments (Path Splitting)

## 1. Architectural Role & Intent
Splits a user-supplied slash path such as `acme/security/s3/public_bucket` into its namespace, policy, and rule parts, **by position**: the last segment is the rule, the one before it the policy, and the rest the namespace. A path may also name a policy alone, so there are two readings, policy path first and then rule path. It is the bridge between the flat strings a CLI user or an HTTP caller sends and the exact-match lookups in [[index.resolve]].

## 2. Graph Edges (Strict Relational Data)

| Source (Subject) | Relationship (Predicate) | Target (Object) | Context / Data Payload Flow |
| :--- | :--- | :--- | :--- |
| `index.segments` | `DEPENDS_ON` | [[ast]] | Splits and joins on `ast.FQNSeparator`. |
| `index.segments` | `DEPENDS_ON` | [[xerr]] | Returns `ErrNamespaceNotFound` and `ErrPolicyNotFound`. |
| `index.segments` | `DEPENDS_ON` | [[index.namespace]] | `checkNameAvailable` rejects a namespace and a policy with the same path, so at most one reading matches. |
| `index.segments` | `CALLS` | [[index.resolve]] | Tries `ResolvePolicy` for each reading; probes `ResolveNamespace` per prefix only to choose the error. |
| [[cmd]] | `CALLS` | [[index.segments]] | Turns a command-line target into a namespace/policy/rule triple. |
| [[api.handle_decision]] | `CALLS` | [[index.segments]] | Turns the tail of a `/decision/` URL into the same triple. |

## 3. Interface Contracts & Public Surface

- **Signature:** `(*Index).ResolveSegments(path string) -> (ns, policy, rule string, err error)`
  - **Behavior:** Splits on `/` and drops empty segments. With two or more segments it reads all but the last as the namespace and the last as the policy, and returns an empty rule when that policy exists. Otherwise, with three or more, it reads the last as the rule and the one before it as the policy.
  - **Side Effects:** None.
  - **Exceptions:** when neither reading matches, `ErrPolicyNotFound` if some prefix of the path is a namespace, else `ErrNamespaceNotFound`. Both carry the path as given.

## 4. Operational Context & Gotchas
- **Statefulness:** Stateless.
- **Performance/Scale Notes:** At most two policy lookups for a path that resolves; the prefix walk runs only on failure.
- **Dependencies Risk:**
  - **One answer depends on the index's conflict check.** For `a/b/c` the policy reading needs a namespace `a/b` and the rule reading a policy `a/b`. The index rejects a pack with both, in either load order (`TestNamespaceAndPolicyWithTheSamePathConflict`). Anything that adds namespaces another way must keep that check.
  - **Empty segments are skipped, not rejected.** `a//b` and `a/b` resolve identically, and a leading or trailing slash is tolerated, so malformed input is silently normalised rather than reported.
  - **Segments after the rule are an error**, since [#346](https://github.com/sentrie-sh/sentrie/issues/346). They used to be dropped.
  - **The returned rule is not verified to exist.** Unlike the namespace and policy, the rule name is passed through unchecked - callers must resolve it themselves and handle the miss.
  - **The empty-rule return is indistinguishable from a rule literally named `""`**, which cannot occur in practice but means callers should test for the empty string rather than expecting an error.
