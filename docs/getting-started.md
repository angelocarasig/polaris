# Getting Started

Polaris orchestrates AI coding agents using skills. You write skills, Polaris schedules and runs them. Read the [Introduction](/introduction) first if you haven't. This page gets you from zero to a running polaris loop.

## Install

Give this prompt to your coding agent ([Claude Code](https://docs.anthropic.com/en/docs/claude-code), [Codex CLI](https://github.com/openai/codex), etc.):

```md
Install Polaris and set up this project. Follow the instructions at
https://raw.githubusercontent.com/angelocarasig/polaris/main/INSTALL.md
```

The agent installs the binary, creates a config, writes schedule and execute skills tailored to your project, seeds a backlog, and gets the loop running.

::: details Manual install

::: code-group

```sh [Mac]
brew install angelocarasig/tap/polaris
```

```sh [Linux]
curl -Lo polaris https://github.com/angelocarasig/polaris/releases/latest/download/polaris-linux-amd64
chmod +x polaris
sudo mv polaris /usr/local/bin/
```

```powershell [Windows]
Invoke-WebRequest -Uri https://github.com/angelocarasig/polaris/releases/latest/download/polaris-windows-amd64.exe -OutFile polaris.exe
Move-Item polaris.exe "$env:USERPROFILE\AppData\Local\Microsoft\WindowsApps\"
```

:::

Verify: `polaris --version`

You also need **Git** and at least one agent CLI. Then follow the steps in [INSTALL.md](https://github.com/angelocarasig/polaris/blob/main/INSTALL.md) manually.

:::

## Run `polaris start` and watch it work

Run:

```sh
polaris start
```

This launches the polaris loop and a local web UI so you can monitor what's happening. The polaris loop works in three phases:

1. **Schedule**: the scheduler reads the backlog and writes orders.
2. **Execute**: Polaris spawns an agent in its own worktree. The agent runs the assigned skill and commits.
3. **Merge**: in `auto` mode, completed work merges back automatically. In `supervised` or `manual` mode, the worktree is left for your review.

This keeps going until the backlog is empty or you stop it.

## Review the output

After an agent finishes:

- **Commits** appear on the agent's branch. Each agent gets its own worktree, so concurrent work stays isolated.
- **Web UI** shows a live event feed, the order queue, and stage status for each session. In `supervised` or `manual` mode, the reviews page lets you approve or reject work before it merges.
- **Backlog updates**: completed items get marked done in the backlog.

Run `polaris status` to see the current polaris loop state from the terminal.

## Next steps

- [FAQ](/reference/faq): common questions about Polaris
- [Skills](/concepts/skills): how to write and compose skills
- [Scheduling](/concepts/scheduling): how the scheduler decides what to do
- [Brain](/concepts/brain): optional persistent memory vault
- [Glossary](/reference/glossary): quick reference for Polaris terminology
- [Configuration](/reference/configuration): all config options
- [Cookbook](/cookbook/): patterns and recipes to copy
