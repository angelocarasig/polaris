Back to [[index]]

# The PreToolUse Hook Enforces Roles, Worktrees and Simulator Leases

Skill text alone did not stop agents bending their roles (ALE-1): teachers drafted product code in `drafts/` for students to copy, made their own `git worktree` in /tmp, and handed their leased simulator UDID to students. `polaris enforce hook pre-tool-use` (matcher `Write|Edit|MultiEdit|NotebookEdit|Bash`) now refuses these as code.

- **Who is calling** comes only from the session env Polaris sets: `POLARIS_AGENT_ID` + `POLARIS_ROLE` for agents (loop/agents.go), and for the drive stage `POLARIS_ROLE=driver` (loop/cook_spawn.go). Other stages (resolve, land) have no role and keep writing source.
- **Source writers** are `student` and `tester` only. This is narrower than `state.WritesCode` (which decides who may share the order branch): scribe, chronicler and pilot may change their branch but not source files. Source = `[enforce] source_extensions` (nil means `config.DefaultSourceExtensions`, `[]` means none).
- **Bash is read as text** (enforce/shell.go): heredoc bodies are cut out, quotes removed, `NAME=value` substituted into later words, `sh -c` strings recursed. Skill scripts (`audit/run.sh` uses `git worktree add`) are never seen, which is intended: Polaris trusts its own scripts. A target built from a variable the hook cannot see passes.
- **Simulator checks** read leases from `state.snapshot.json` only when the command mentions simctl/xcodebuild/axe, a UUID or a `polaris-` clone name. No order or no snapshot means no check (fail open, like the stop hook). `booted`, model names and `simctl delete unavailable` count as unleased targets.
- **Denials are recorded** in `<runtime>/orders/<order>/enforce.ndjson` (`enforce.Denial`, `enforce.ReadDenials`), one JSON line per refusal with rule `source-write`, `git-worktree`, `simulator` or `new-markdown`, for the order timeline and the chronicler to count role breaches.

Every reason says what to do instead; a bare "refused" makes agents look for a way around.

See also [[codebase/simulator-namespace-is-shared-across-projects]], [[codebase/session-scratch-and-blocking-sim-acquire]].
