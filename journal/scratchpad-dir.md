# scratchpad-dir

## Binaek Sarkar (binaek89@gmail.com)

### 2026-12-03 11:45 - Add the scratchpad directory rule
- Standalone conventions change, no issue. Prompted while picking up #340: an agent wrote PR and issue body drafts under `/private/tmp`, which tripped a permission prompt, and the user asked for a scratchpad inside the project directory, recorded in `.agentrules/` rather than an agent's local memory.
- New rule `.agentrules/scratchpad.md`: throwaway files go in the primary checkout's `.claude/scratchpad/`. Worktrees share it (`../../.claude/scratchpad/` from `worktrees/<branch>`), so one place holds every branch's leftovers.
- Chose `.claude/scratchpad/` because `.claude/` already holds local, uncommitted agent settings. Added `.claude/scratchpad/` to `.gitignore` so nothing from it can be committed by accident; the rest of `.claude/` is left as it is.
- `implement-review-test-loop.md` said "the session's scratch directory" for shared briefs and throwaway clones; both now link the rule.
- Linked from `AGENTS.md` under "How I work here", next to the worktree rule's neighbours, with keywords for `/tmp` and temp files so a search finds it.
