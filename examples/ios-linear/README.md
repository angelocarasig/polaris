# iOS + Linear Example

The `.polaris/` folder of an iOS app whose backlog lives in Linear. Every stage comes from the shared skills library, and each PR carries a demo video, screenshots, test results and a docs summary. Copy `.polaris/` into the root of your app's repo and adjust the names.

## What's Here

```
.polaris/config.toml                    # [tracker.linear], [github], [proof.ios], [polling]
.polaris/.gitignore                     # Keeps state/ and worktrees/ out of git
.polaris/proof/flows/search-filter.txt  # A sample AXe demo flow
.polaris/proof/pr-body.md               # Optional PR body layout (moves Quality above Docs)
```

## Before you start

- **Linear:** a team (the `team` key, `ENG` here) whose workflow has the custom states **Merging** and **Rework** besides Todo, In Progress, In Review, Done and Canceled. Create a `polaris` label: only issues with it are scheduled. Export a personal API key as `LINEAR_API_KEY`.
- **GitHub:** the repo's `origin` remote on github.com, and `gh` 2.99 or newer, logged in with push access.
- **iOS:** Xcode with a shared scheme, [AXe](https://github.com/cameroncooke/AXe) 2.2 or newer and `ffmpeg` on `PATH`, and a simulator named `Golden`. Polaris clones it for each order and never changes it.
- **Skills:** `polaris skills install --from <polaris checkout>/library/skills`.

## How It Works

1. The scheduler picks up Linear issues in `Todo` with the `polaris` label and writes one order per issue: `execute`, `verify-ios`, `test-proof`, `docs`, `quality`, `reflect`.
2. Polaris moves the issue to In Progress when the first stage starts, and opens a draft PR after the first commit.
3. `verify-ios` runs the flow in `.polaris/proof/flows/` whose name matches the feature, or writes a new one, and records the demo. `test-proof` attaches `xcodebuild test` results.
4. When the last stage finishes, Polaris publishes the PR body with the proof, marks the PR ready and moves the issue to In Review.
5. Move the issue to **Merging** to approve, or to **Rework** with PR comments to request changes. Polaris polls Linear and GitHub every 30 seconds.

## Writing flows

One AXe step per line, with no simulator ID. `# screenshot: <name>` marks a state the reviewer should see. Tap by accessibility identifier (`--id`) and add `--wait-timeout 5` to every tap.
