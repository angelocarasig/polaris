# Model Routing

Not every task needs the same model. Formatting a file is a waste of Opus. Designing an architecture is a bad fit for a small, fast model. Polaris's routing system lets you match models to tasks.

## Defaults

Set your default model in `.polaris/config.toml`:

```toml
[routing.defaults]
provider = "claude"
model = "claude-opus-5-5"
```

Every stage inherits this unless the scheduler sets `with` and `model` on the stage.

## Stage-level override

The scheduler can set `with` (the provider) and `model` directly per stage in `.polaris/state/orders-next.json`:

```json
{
  "orders": [
    {
      "id": "5",
      "title": "Refactor utils to use new date library",
      "stages": [
        { "do": "execute", "with": "codex", "model": "gpt-5.4" },
        { "do": "test-proof", "with": "claude", "model": "claude-sonnet-5-5" },
        { "do": "docs", "with": "claude", "model": "claude-sonnet-5-5" },
        {
          "do": "quality",
          "with": "claude",
          "model": "claude-opus-5-5",
          "extra_prompt": "Check the refactor for timezone edge cases"
        }
      ]
    }
  ]
}
```

This gives the scheduler full control, and allows you to define your own criteria for routing tasks to the right model. The shared library's `schedule` skill ships a default model per pipeline stage in its `references/model-routing.md`: opus for planning, implementation and review, sonnet for `test-proof` and `docs`, whose scripts do most of the work.
