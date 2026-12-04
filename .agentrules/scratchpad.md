# Scratchpad Directory

Throwaway files go in `.claude/scratchpad/` at the root of the primary checkout, never in `/tmp`, `/private/tmp` or a tool's own session temp directory.

**Why:** Paths outside the project trip permission prompts and stall unattended work. One known location also makes leftovers easy to find and clear, and `.gitignore` keeps them out of every branch.

**How to apply:**

- Use it for anything that is not part of a change: PR and issue body drafts, subagent briefs, probe packs and policies, built binaries, captured command output and logs, and throwaway clones.
- Every worktree shares the primary checkout's folder. From `worktrees/<branch>` it is `../../.claude/scratchpad/`; prefer the absolute path in commands and subagent prompts.
- Create it with `mkdir -p` when it is missing. Never commit anything from it.
- Throwaway Go programs still go in `sandbox.go` ([Sandbox programs](sandbox.md)); the scratchpad holds the files around them.
- Clear what you created once the work it served has merged or been dropped.

Related: [Sandbox programs](sandbox.md), [Always work in a worktree](work-in-worktree.md), [Implement, test and review loop](implement-review-test-loop.md), [Token efficiency](token-efficiency.md)
