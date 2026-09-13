# Getting Started

Polaris orchestrates AI coding agents using skills. You write skills, Polaris schedules and runs them, and each piece of work comes back as a PR with proof attached. Read the [Introduction](/introduction) first if you haven't. This page gets you from zero to a running polaris loop.

## Install

Give this prompt to your coding agent ([Claude Code](https://docs.anthropic.com/en/docs/claude-code), [Codex CLI](https://github.com/openai/codex), etc.):

```md
Install Polaris and set up this project. Follow the instructions at
https://raw.githubusercontent.com/angelocarasig/polaris/main/INSTALL.md
```

The agent installs the binary, links the shared skills, creates `.polaris/` with a config and a backlog, and gets the loop running.

::: details Manual install

::: code-group

```sh [Mac]
brew install angelocarasig/tap/polaris
```

```sh [Linux]
# Use polaris_linux_arm64.tar.gz on ARM.
curl -L https://github.com/angelocarasig/polaris/releases/latest/download/polaris_linux_amd64.tar.gz | tar -xz polaris
sudo mv polaris /usr/local/bin/
```

```powershell [Windows]
# Use polaris_windows_arm64.zip on ARM.
Invoke-WebRequest -Uri https://github.com/angelocarasig/polaris/releases/latest/download/polaris_windows_amd64.zip -OutFile polaris.zip
Expand-Archive polaris.zip -DestinationPath polaris
Move-Item polaris\polaris.exe "$env:USERPROFILE\AppData\Local\Microsoft\WindowsApps\"
```

:::

Verify: `polaris --version`

Then follow the steps in [INSTALL.md](https://github.com/angelocarasig/polaris/blob/main/INSTALL.md) manually.

:::

## Requirements

- **Git** and at least one agent CLI (Claude Code or Codex).
- **For PRs:** a github.com remote (`origin` by default) and [`gh`](https://cli.github.com) **2.99 or newer**, logged in with `gh auth login` and with push access. Older `gh` can't attach proof media, so `polaris start` stops and tells you to upgrade. Without a GitHub remote, orders still run and wait in review on their branches, but there's no PR to land.
- **For iOS proof:** Xcode, [AXe](https://github.com/cameroncooke/AXe) 2.2 or newer (`brew install cameroncooke/axe/axe`) and `ffmpeg`. Only needed with `[proof.ios]`.

## The shared skills

The delivery pipeline's skills live in the Polaris repository's `library/skills/`. Link them into `~/.polaris/skills` from a checkout:

```sh
git clone https://github.com/angelocarasig/polaris ~/polaris
polaris skills install --from ~/polaris/library/skills
```

That gives you `schedule` and `drive`, the role skills the driver's agents use, and `land` and `resolve`, which Polaris adds after review. A skill with the same name in your project's `.polaris/skills/` wins over the shared one.

## The `.polaris/` folder

Everything Polaris reads and writes lives in one folder at the project root:

```
.polaris/
  config.toml      # configuration
  .gitignore       # ignores state/ and worktrees/
  todos.md         # the local tracker backlog
  skills/          # project skills; override the shared ones
  brain/           # notes and plans (optional)
  proof/flows/     # AXe demo flows for iOS proof
  state/           # runtime state: mise, orders, sessions, proof (gitignored)
  worktrees/       # one worktree per active order (gitignored)
```

The first `polaris start` creates `config.toml`, `.gitignore`, `skills/` and `proof/flows/`. Commit everything except `state/` and `worktrees/`.

Coming from an older Polaris that kept its config file at the project root? Run `polaris migrate` to preview the move, then `polaris migrate --apply`.

## Pick a tracker

**Local tracker.** Add numbered items to `.polaris/todos.md`:

```markdown
# Todos

<!-- next-id: 2 -->

## Inbox

1. [ ] Add a --version flag to the CLI
```

**Linear.** Point Polaris at a team:

```toml
[tracker.linear]
team = "ENG"
```

Then, in Linear:

1. Add the custom workflow states **Merging** and **Rework** to the team.
2. Create a **`polaris`** label and add it to the issues Polaris should work on.
3. Create a personal API key and export it: `export LINEAR_API_KEY=lin_api_...`.

See [Tracker](/concepts/tracker) for state mapping and everything Polaris writes back.

## Run `polaris start` and watch it work

Run:

```sh
polaris start
```

This launches the polaris loop and a local web UI so you can monitor what's happening. Each backlog issue goes through these steps:

1. **Schedule**: the scheduler reads the backlog and writes one order per issue.
2. **Drive**: Polaris creates the order's branch and worktree and starts the order's driver. It runs role agents there: a gatherer and a design reviewer, teacher and student pairs that write the change, an auditor and a code reviewer, then the verifiers (tests, a demo for iOS apps), docs and a chronicler. Their work lands on the branch.
3. **Review**: Polaris opens a PR after the first commit and, when the driver runs `polaris order ready`, publishes the proof in the PR description and marks it ready.
4. **Land**: once the PR is approved, a `land` stage rebases it, re-runs the checks and squash-merges it.

In `supervised` mode (the default) you approve each PR. In `auto` mode Polaris approves it for you. See [Modes](/concepts/modes).

## Review the output

- **Board**: the web UI opens on a board of tracker issues by state. Click a card for the issue's page: its stages, its workpad and its PR.
- **Review page**: the PR's conversation with the demo video, screenshots, test results and docs summary, plus a Files changed tab. **Approve** moves the issue to Merging. **Request changes** posts your comment on the PR and moves it to Rework, and a new `drive` stage addresses it (with the shared library's `schedule` skill).
- **GitHub**: the same PR, with the same proof attached. With Linear you can approve by moving the issue to Merging there.
- **New issue**: file a tracker issue from the board without leaving Polaris.

Run `polaris status` to see the current polaris loop state from the terminal.

## Next steps

- [FAQ](/reference/faq): common questions about Polaris
- [Skills](/concepts/skills): how to write and compose skills
- [Scheduling](/concepts/scheduling): how the scheduler decides what to do
- [Tracker](/concepts/tracker): the local tracker and Linear
- [Brain](/concepts/brain): optional persistent memory vault
- [Glossary](/reference/glossary): quick reference for Polaris terminology
- [Configuration](/reference/configuration): all config options
- [Cookbook](/cookbook/): patterns and recipes to copy
