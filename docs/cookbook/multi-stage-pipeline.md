# Multi-Stage Pipeline

The minimal loop runs a single skill per order. Real projects need more: implement, then test, then record the change. Multi-stage orders chain skills together on one branch, so the PR carries every stage's commits and proof. The same files are in the repository's [`examples/multi-skill`](https://github.com/angelocarasig/polaris/tree/main/examples/multi-skill).

## What changes from the minimal setup

You add more skills and tell the scheduler to create orders with multiple stages. The config also raises concurrency.

## Configuration

`.polaris/config.toml`:

```toml
mode = "supervised"

[routing.defaults]
provider = "claude"
model = "claude-sonnet-5-5"

[skills]
paths = [".polaris/skills", "~/.polaris/skills"]

[concurrency]
max_concurrency = 2
```

`max_concurrency = 2` lets two orders be mid-pipeline at once, each in its own worktree on its own branch.

## Additional skills

The execute skill is the same as the [minimal loop](minimal-polaris-loop). You add two more.

### Test

`.polaris/skills/test/SKILL.md`:

```yaml
---
name: test
description: Runs the project test suite and registers the results as proof.
schedule: "After execute in every order, to prove the change passes the tests"
stage_kind: proof
---

# Test

Run the project's test suite on the order branch and register the results,
so the reviewer sees them in the PR.

1. Run the test commands for the project.
2. Outside the worktree, write a markdown summary (tests.md) and its
   metadata (tests.json): {passed, failed, skipped, duration_s,
   coverage_pct, failures: [{name, message, file, line}]}.
3. Register them: `polaris proof add tests.md --kind tests --title "Tests: <passed>/<total> passed" --meta-json tests.json`.
4. If tests fail because of this order's change, fix the cause and commit.
```

`polaris proof add` is how a stage attaches evidence to the PR. Polaris renders `tests` proof as a results table in the PR description. `stage_kind: proof` makes the stage run again after every rework round and rebase, so the results always match the code under review. The library's `test` skill does the same with scripts for `go test`, vitest, jest and `xcodebuild test`, including coverage change against the base.

### Changelog

`.polaris/skills/changelog/SKILL.md`:

```yaml
---
name: changelog
description: Adds the order's change to CHANGELOG.md.
schedule: "Last stage of every order, after test"
---

# Changelog

Add one line for this order's change under `## Unreleased` in `CHANGELOG.md`.
Read `git log --oneline main..HEAD` to see what the order changed. Commit with
`docs(changelog): <summary>`.
```

Both skills have `schedule` fields, which registers them as schedulable skills the scheduler can include in orders.

## Multi-stage orders

The scheduler now creates orders with three stages instead of one:

```json
{
  "orders": [
    {
      "id": "1",
      "title": "Add /healthz endpoint",
      "rationale": "Adds a /healthz endpoint so load balancers can check the API is up.",
      "stages": [
        { "do": "execute", "prompt": "Add a /healthz endpoint that returns 200" },
        { "do": "test" },
        { "do": "changelog" }
      ]
    }
  ]
}
```

Stages run in sequence within an order. The test stage starts from execute's commits, and changelog from test's. If any stage fails, the order stops, keeping its branch and PR, until you requeue it.

## Project principles

`.polaris/brain/principles.md`:

```markdown
- Test before review. Never send a PR to review with a failing test suite.
- Small changes. Each commit should be one logical change.
- One-line commits: `<type>: <subject>`, with no body and no AI attribution.
```

Principles give the agent context about how your project works. The execute skill reads them to understand coding standards.

## How the pipeline runs

```sh
polaris start
```

1. The scheduler reads the backlog and creates multi-stage orders.
2. Polaris creates the order's branch and worktree. An agent runs execute there, implements the change, and commits. Polaris opens a draft PR.
3. In the same worktree, an agent runs the test suite and registers the results.
4. Changelog records the change. Polaris publishes the proof in the PR description and marks it ready for review.
5. With `max_concurrency = 2`, a second order can start while the first is mid-pipeline.

Request changes on the PR, and the order's first work stage runs again on the same branch with your comments, followed by the proof stages.
