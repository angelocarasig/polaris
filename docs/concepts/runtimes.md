# Runtimes

A runtime is where an agent session executes. Polaris ships with two: local processes and [Sprites](https://sprites.dev) cloud sandboxes. The scheduling agent can pick a runtime per stage, or you can set a project-wide default.

Delivery orders (every order that changes files) run on the `process` runtime only. Their stages share one local worktree and commit to a local order branch, which a remote sandbox can't do. See [Delivery orders need `process`](#delivery-orders-need-process).

## Process

The default runtime. Runs agent CLIs as child processes on the host machine, each in its order's worktree under `.polaris/worktrees/`.

No setup required. It works out of the box.

```toml
[runtime]
default = "process"

[runtime.process]
max_concurrent = 4
```

`max_concurrent` defaults to 4. This caps how many local agent processes run simultaneously, independent of the global `max_concurrency` ceiling.

## Sprites

Cloud sandboxes via [sprites.dev](https://sprites.dev). Each agent runs in an isolated cloud VM with its own filesystem and git checkout, and pushes its work to a remote branch.

```toml
[runtime.sprites]
token_env = "SPRITES_TOKEN"
sprite_name = "my-project"
max_concurrent = 20
```

| Field           | Description                                                |
| --------------- | ---------------------------------------------------------- |
| `token_env`     | Environment variable holding your Sprites API token        |
| `base_url`      | Override the default Sprites API endpoint                   |
| `sprite_name`   | Name of the sprite to use for sessions                     |
| `git_token_env` | Environment variable for git auth (defaults to `GITHUB_TOKEN`) |
| `max_concurrent`| Per-runtime concurrency cap (default 50)                   |

## Delivery orders need `process`

A stage that runs on sprites pushes to a remote branch instead of committing to the order branch, so Polaris fails it when the session completes: `sprites runtime is not supported for delivery orders`. By then the session has already run and spent its tokens.

To catch this before anything runs, Polaris warns at startup when `runtime.default = "sprites"`:

```
config warning: runtime.default: the sprites runtime does not support delivery orders: their stages fail when the session completes Fix: Set runtime.default to "process" in .polaris/config.toml; delivery orders need the process runtime.
```

Keep `runtime.default = "process"`, and don't route delivery stages to sprites in your schedule skill.

## Configuration

Set the project-wide default runtime:

```toml
[runtime]
default = "process"
```

The scheduling agent can override this per stage by setting the `runtime` field in an order's stage:

```json
{
  "stages": [
    {
      "do": "execute",
      "prompt": "Implement the new auth flow",
      "runtime": "process"
    }
  ]
}
```

Process is always available. Sprites requires a valid token in the configured environment variable. Polaris checks for this at startup and only advertises runtimes that have working credentials, in `routing.available_runtimes` in the mise.

### Teaching your scheduler to use runtimes

You teach the scheduler how to pick runtimes by writing instructions in your `schedule` skill. For example:

```markdown
## Runtime Routing

Set `"runtime": "process"` on every stage of an issue order. Delivery
orders commit to a local branch, which only the process runtime supports.
```

Because the scheduler is just a skill, you have full control over how it assigns runtimes.
