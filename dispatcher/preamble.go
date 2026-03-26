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
- Commit with conventional commit messages
- Run verification before finishing (tests, lint, build)
- Write learnings to .polaris/brain/ files when you discover something notable
- Register proof with ` + "`" + `polaris proof add` + "`" + ` (see your skill).
`

func buildSessionPreamble() string { return polarisPreamble }
