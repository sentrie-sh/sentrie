# 337-4-pack-describe-references

## Binaek Sarkar (binaek89@gmail.com)

### 2026-12-29 02:17 - Pick up layer 4 of #337
- Top layer of the stack, cut from `337-3-pack-describe-item`.
- Scope: `referenced_by` for every kind of item, and what a rule reads: facts, `data` and rules of its policy, directly or through `let`s.

### 02:22 - Implement references and rule reads
- `index/references.go` lists every reference in the pack once; `cmd` derives both `referenced_by` and `reads` from that list. The existing expression and type walks supply the sites. They now also say which declaration a site is written in.
- Names resolve in the runtime's order, checked with a pack: a block `let` named like a fact does not hide the fact, so a rule that declares one still reads the fact.
- Decision: `reads` holds the policy's own entries for facts, data and rules rather than names. A consumer parses one shape, and a data read keeps the `target` #339 needs.
- Decision: `reads` follows lets and stops at rules. A read rule is listed, and what it reads is found by describing it.
- Decision: an entry of `referenced_by` names an item that can itself be described, so a reference in a fact, let or data declaration counts as its policy's. An export is not a reference; `exported` already says it.
- Decision: for a namespace or policy, `referenced_by` holds the references from outside it to something it holds. #337 leaves this open.
- The text format says `used by`, because `referenced by` is wider than the label column.
