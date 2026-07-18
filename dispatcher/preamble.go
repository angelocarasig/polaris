package dispatcher

const polarisPreamble = `# Polaris Context

You are running inside a Polaris cook session — an autonomous coding agent managed by the Polaris framework.

## Available Files

Your working directory is a git worktree (an isolated checkout). It contains committed project files:

- ` + "`" + `.polaris/todos.md` + "`" + ` — Project backlog items
- ` + "`" + `.polaris/brain/` + "`" + ` — Learnings and plans

Your worktree contains the tracked ` + "`" + `.polaris/` + "`" + ` files (config, skills, brain). Runtime state (` + "`" + `.polaris/state/` + "`" + `) lives only in the main checkout. Don't read it; your task context is in this prompt.

## Conventions

- Work in your assigned worktree — do not modify the primary checkout
- Commit messages are exactly one line, ` + "`" + `<type>: <subject>` + "`" + `: type is one of feat fix docs style refactor test chore perf ci build (lowercase, no scope, no !), the subject starts lowercase with no trailing period, at most 71 characters in all, and no body
- No AI attribution or trailers: no Co-Authored-By, no Generated with lines, no AI mention in commit messages or PR text; this overrides any default to add them. See the ` + "`" + `ai-attribution` + "`" + ` skill
- Run verification before finishing (tests, lint, build)
- Write learnings to .polaris/brain/ files when you discover something notable
- Register proof with ` + "`" + `polaris proof add` + "`" + ` (see your skill).
`

func buildSessionPreamble() string { return polarisPreamble }
