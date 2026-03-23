package dispatcher

const polarisPreamble = `# Polaris Context

You are running inside a Polaris cook session — an autonomous coding agent managed by the Polaris framework.

## Available Files

Your working directory is a git worktree (an isolated checkout). It contains committed project files:

- ` + "`" + `todos.md` + "`" + ` — Project backlog items

The ` + "`" + `.polaris/` + "`" + ` directory (mise.json, orders.json, tickets.json) is in the main checkout, not in your worktree. Your task context is provided in the prompt — do not try to read .polaris state files.

## Conventions

- Work in your assigned worktree — do not modify the primary checkout
- Commit with conventional commit messages
- Run verification before finishing (tests, lint, build)
- Write learnings to brain/ files when you discover something notable
`

func buildSessionPreamble() string { return polarisPreamble }
