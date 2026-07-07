# Install Polaris

Polaris is a skill-based agent orchestration framework. You write skills (markdown files describing what an agent should do) and Polaris's loop schedules and runs them. Think kitchen brigade: a head chef (the scheduler) reads the backlog, writes orders, and dispatches line cooks (agents) to do the work.

## How the loop works

The scheduler reads `.polaris/state/mise.json` (project state: backlog, active agents, history, registered skills) and writes `.polaris/state/orders-next.json`. One tracker issue is one order, one branch and one PR. Each order's stages run one at a time in the order's own worktree and commit to its branch: implementation, then proof (tests, docs, an iOS demo), then a quality review.

When the stages finish, Polaris publishes the proof in the PR description and the order waits in review. Approving it (the tracker state Merging) runs a `land` stage that rebases, re-checks and squash-merges the PR. Requesting changes (Rework, with PR comments) runs a `revise` stage on the same branch.

## The `schedule` frontmatter field

Polaris adds one thing to skills: a `schedule` field in the YAML frontmatter. Skills without it work normally (agents invoke them directly). Skills with it become autonomous. The scheduler reads the `schedule` value as prose and decides when conditions are met.

```yaml
schedule: "After execute completes and all tests pass."
```

The shared skills library already has a complete pipeline, so most projects start with no skills of their own.

---

## Setup

Work through these steps in order. Each has a skip condition. If the check passes, move on.

### 1. Install the binary

**Skip if:** `polaris --version` succeeds.

Detect the platform and install:

- **macOS:** `brew install angelocarasig/tap/polaris`
- **Linux:** download `polaris_linux_<arch>.tar.gz` (`amd64` or `arm64`) from `https://github.com/angelocarasig/polaris/releases/latest/download/`, extract the `polaris` binary and put it on PATH:
  ```sh
  curl -L https://github.com/angelocarasig/polaris/releases/latest/download/polaris_linux_amd64.tar.gz | tar -xz polaris
  sudo mv polaris /usr/local/bin/
  ```
- **Windows:** download `polaris_windows_<arch>.zip` from the same place, extract `polaris.exe` and put it on PATH:
  ```powershell
  Invoke-WebRequest -Uri https://github.com/angelocarasig/polaris/releases/latest/download/polaris_windows_amd64.zip -OutFile polaris.zip
  Expand-Archive polaris.zip -DestinationPath polaris
  Move-Item polaris\polaris.exe "$env:USERPROFILE\AppData\Local\Microsoft\WindowsApps\"
  ```

Verify: `polaris --version` prints a version string.

### 2. Link the shared skills

**Skip if:** `~/.polaris/skills/land/SKILL.md` exists.

The delivery skills (`schedule`, `plan`, `execute`, `verify-ios`, `test-proof`, `docs`, `quality`, `reflect`, `revise`, `land`, `resolve`) live in the Polaris repository's `library/skills/`. Clone it once, or pull an existing clone, then link them:

```sh
git clone https://github.com/angelocarasig/polaris ~/polaris
polaris skills install --from ~/polaris/library/skills
```

This creates one symlink per skill in `~/.polaris/skills`. If it refuses because a real folder or another link has a skill's name, show the user the conflicts and ask before removing anything.

### 3. Install the polaris skill

**Skip if:** `.polaris/skills/polaris/SKILL.md` AND both files in `.polaris/skills/polaris/references/` exist.

If only some files exist (interrupted install), fetch the missing ones.

The polaris skill teaches agents how to use the CLI and write skills. Copy it verbatim from GitHub:

```
https://raw.githubusercontent.com/angelocarasig/polaris/main/.polaris/skills/polaris/SKILL.md
https://raw.githubusercontent.com/angelocarasig/polaris/main/.polaris/skills/polaris/references/skill-authoring.md
https://raw.githubusercontent.com/angelocarasig/polaris/main/.polaris/skills/polaris/references/configuration.md
```

Write them to the same paths under the project root (`.polaris/skills/polaris/...`). Create directories as needed.

### 4. Configure

**Skip if:** `.polaris/config.toml` exists.

If `polaris status` refuses because the project still uses the legacy layout (a config file at the project root), run `polaris migrate`, show the user the plan, and run `polaris migrate --apply` once they agree. Then continue with step 5.

Ask the user which provider they use: **Claude** or **Codex**. Then write `.polaris/config.toml`.

For **Claude**:
```toml
mode = "supervised"

[routing.defaults]
provider = "claude"
model = "claude-opus-5-5"
```

For **Codex**:
```toml
mode = "supervised"

[routing.defaults]
provider = "codex"
model = "gpt-5.4"
```

Also write `.polaris/.gitignore`:

```
state/
worktrees/
```

The default skill paths are `.polaris/skills`, then `~/.polaris/skills`, so there's no `[skills]` section to add. Ask whether the project is an iOS app. If it is, add `[proof.ios]` with its `.xcodeproj` or `.xcworkspace` and shared scheme. See the polaris skill's configuration reference for every option.

### 5. Choose the tracker

**Skip if:** `.polaris/todos.md` exists, or `.polaris/config.toml` has a `[tracker.linear]` section.

Ask the user whether their backlog lives in Linear.

**No (local tracker):** create `.polaris/todos.md`:

```markdown
# Todos

<!-- next-id: 2 -->

## Inbox

1. [ ] <first task>
```

Ask the user what they want to work on and set that as the first task line.

**Yes (Linear):** add to `.polaris/config.toml`, with their team key:

```toml
[tracker.linear]
team = "ENG"
```

Then tell the user to do these in Linear, and wait until they confirm:

1. Add the custom workflow states **Merging** and **Rework** to the team.
2. Create a `polaris` label and add it to the issues Polaris should work on.
3. Create a personal API key and export it as `LINEAR_API_KEY` in their shell profile.

### 6. Check GitHub

**Skip if:** `gh --version` reports 2.99 or newer and `gh auth status` shows a login for github.com.

PRs need the project's `origin` remote on github.com and `gh` 2.99 or newer, logged in with push access. Older `gh` can't attach proof media. If `gh` is missing or old, tell the user to install or upgrade it, then run `gh auth login`. Without a GitHub remote, Polaris still runs orders on their branches, but there's no PR to review or land.

For iOS projects, also check that `axe` (2.2 or newer) and `ffmpeg` are on PATH, and that a simulator named `Golden` exists (`xcrun simctl list devices`).

### 7. Project skills (optional)

**Skip if:** the user doesn't want to customize the pipeline.

A skill in `.polaris/skills/<name>/` replaces the shared one with the same name. The usual one to customize is `execute`: copy `~/.polaris/skills/execute/` into `.polaris/skills/execute/` and adapt its verification commands and conventions to this project.

Start by understanding how your human works. Read the conversation history in `~/.claude/` and `~/.codex/` for this project. Look at what commands they run, how they test, how they review code. Existing code, CI config and test commands fill in the rest.

Skills describe process, not individual tasks. The order tells the agent *what* to do. The skill tells it *how*. Don't bake current backlog items into a skill.

### 8. First run

Tell the user to start the loop:

```
polaris start
```

The scheduler reads the backlog, and the loop begins. The web UI opens on a board of tracker issues. Each issue's PR shows up on the review page when its stages finish.
