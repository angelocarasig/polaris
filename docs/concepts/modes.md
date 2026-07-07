# Modes

Polaris has three run modes that control how much autonomy agents have. Every mode delivers work the same way: one PR per tracker issue, with proof attached. The mode decides who approves that PR, and whether work starts on its own.

## The three modes

### Auto

Full autonomy. The scheduler picks work, agents execute, and Polaris approves each PR as soon as it reaches review. The `land` stage then rebases, re-checks and merges it. No human in the polaris loop.

Use auto mode for projects with good test coverage, or when you want agents to work unattended. Every change still lands as its own squash-merged PR, so it's easy to find and revert.

### Supervised

The default. The scheduler picks work and agents execute automatically, but every PR waits for your review. You read the diff and the proof, then approve or request changes, from the review page in the web UI or by moving the issue in your tracker.

Use supervised mode when you trust agents to do the work but want to see the results before they hit the main branch.

### Manual

You control everything. No automatic scheduling, no automatic dispatch, and every PR waits for your review. You trigger each step.

Use manual mode for high-stakes changes: production deployments, database migrations, security-sensitive code.

## Setting the mode

Set the mode in `.polaris/config.toml`:

```toml
mode = "supervised"
```

Valid values: `auto`, `supervised`, `manual`.

The mode can also change at runtime through control commands. Transitions are tracked. The state records what mode was active, when it changed, and why.

## What each mode gates

|              | Schedule | Dispatch | PR approval |
| ------------ | -------- | -------- | ----------- |
| `auto`       | auto     | auto     | auto        |
| `supervised` | auto     | auto     | human       |
| `manual`     | human    | human    | human       |

Approval is a tracker state, not a GitHub review: GitHub doesn't let a PR's author approve their own PR, and Polaris opens PRs as you. Moving an issue to **Merging** approves it; moving it to **Rework** with PR comments sends it back. See [Tracker](/concepts/tracker#review-decisions).

## Trust as a dial

The mode is a trust dial, not a capability switch. All three modes use the same polaris loop, the same skills, the same agents and the same PRs. The only difference is who triggers each step.

A mature project with good tests can run in auto. A new project starts in supervised. Critical infrastructure stays in manual. Move the dial as trust builds.
