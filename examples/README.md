# Examples

Working example projects demonstrating Polaris setups.

## Prerequisites

- [tmux](https://github.com/tmux/tmux)
- [Claude Code](https://docs.anthropic.com/en/docs/claude-code) or [Codex CLI](https://github.com/openai/codex)
- Polaris installed (see [INSTALL.md](../INSTALL.md))

## Projects

### [minimal/](minimal/)

The smallest possible Polaris setup. One schedule skill, one execute skill, a two-item backlog. Demonstrates the core loop: schedule, execute, commit.

Start here if you want to understand how the pieces fit together.

### [multi-skill/](multi-skill/)

Extends the minimal example with custom task types. Adds `test` and `deploy` skills with `schedule` frontmatter so the scheduler can incorporate them into order pipelines. Demonstrates multi-stage orders and routing policies.

## Running an Example

```sh
cd examples/minimal   # or examples/multi-skill
polaris start
```

Polaris reads `.polaris.toml`, discovers skills in `.agents/skills/`, and begins the schedule-execute loop.
