---
schema_version: 1
expected_failure: false
bug: false
source_hash: 524a161346b75bc5a0a7a7d88a9abd0cd082d1b73576b560a69aba5fcc9eb908
---

## Expected

```json
{
  "contains": [
    "'claude'",
    "'--output-format' 'stream-json'",
    "'--permission-mode' 'bypassPermissions'",
    "'--model' 'claude-sonnet-5-5'",
    "'--max-turns' '5'",
    "'--max-budget-usd' '2.50'",
    "'--append-system-prompt' 'skill-system'",
    "< '/tmp/prompt.txt'",
    "2>&1"
  ],
  "omits": []
}
```
