---
schema_version: 1
expected_failure: false
bug: false
source_hash: 63ea61ffd06ac8340cdb73b9271c7810164cfa9672ad8c3ed35c4751cf0f650f
---

## Expected

```json
{
  "contains": [
    "'claude'",
    "'--output-format' 'stream-json'",
    "'--permission-mode' 'bypassPermissions'",
    "'--model' 'claude-sonnet-5-5'",
    "'--append-system-prompt' 'skill-system'",
    "'--dangerously-skip-permissions'",
    "'--verbose'",
    "< '/tmp/prompt.txt'",
    "2>&1"
  ],
  "omits": []
}
```
