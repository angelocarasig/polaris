# Examples

Example projects showing Polaris setups. Everything Polaris reads lives in each project's `.polaris/` folder.

## Prerequisites

- [Claude Code](https://docs.anthropic.com/en/docs/claude-code) or [Codex CLI](https://github.com/openai/codex)
- Polaris installed (see [INSTALL.md](../INSTALL.md))
- The shared skills library linked into `~/.polaris/skills`: `polaris skills install --from <polaris checkout>/library/skills`. It provides the `land`, `revise` and `resolve` stages Polaris adds after review.
- For PRs: a github.com remote and `gh` 2.99 or newer, logged in

## Projects

### [minimal/](minimal/)

The smallest Polaris setup. One schedule skill, one execute skill, a two-item backlog in `.polaris/todos.md`. Each item becomes one order, one branch and one PR.

Start here if you want to understand how the pieces fit together.

### [multi-skill/](multi-skill/)

Extends the minimal example with custom task types. Adds `test` and `changelog` skills with `schedule` frontmatter, so every order runs execute, test and changelog on the same branch.

### [ios-linear/](ios-linear/)

An iOS app with a Linear backlog. Uses only the library skills, so each PR carries a demo video and screenshots from AXe, test results and a docs summary. Shows `[tracker.linear]`, `[github]`, `[proof.ios]`, `[polling]` and a sample AXe flow.

## Running an Example

Copy an example's `.polaris/` folder into a git repository, then:

```sh
polaris start
```

Polaris reads `.polaris/config.toml`, discovers skills in `.polaris/skills/` and `~/.polaris/skills/`, and starts the loop.
