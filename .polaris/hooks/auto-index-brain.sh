#!/bin/bash
# auto-index-brain.sh — PostToolUse hook
# Regenerates .polaris/brain/index.md when .polaris/brain/ files are added or removed.
# Emits bare wikilinks — no LLM-generated descriptions.
# Runs only when the hook's tool_input.file_path is inside /.polaris/brain/.

input=$(cat)

if command -v jq >/dev/null 2>&1; then
    file_path=$(printf '%s' "$input" | jq -r '.tool_input.file_path // empty' 2>/dev/null || true)
else
    # No jq: fall back to a substring check on the raw hook JSON.
    file_path=$(printf '%s' "$input" | grep -o '"file_path"[[:space:]]*:[[:space:]]*"[^"]*"' | head -1 || true)
fi

case "$file_path" in
    */.polaris/brain/*) ;;
    *) exit 0 ;;
esac

set -euo pipefail

BRAIN_DIR="${CLAUDE_PROJECT_DIR}/.polaris/brain"
INDEX="${BRAIN_DIR}/index.md"

[ -d "$BRAIN_DIR" ] || exit 0
[ -f "$INDEX" ] || exit 0

# All .md files except index.md — relative paths without .md extension
# Exclude plans/ subdirectories (they have their own index at plans/index.md)
disk=$(find "$BRAIN_DIR" -name "*.md" ! -name "index.md" -type f \
    | sed "s|^${BRAIN_DIR}/||; s|\.md$||" \
    | grep -v "^plans/.\+/" | grep -v "^archive/plans/.\+/" | sort)

# Wikilinks in current index
indexed=$(sed -n 's/.*\[\[\([^]]*\)\]\].*/\1/p' "$INDEX" | sort)

# Exit fast if nothing changed (no new/removed files)
[ "$disk" = "$indexed" ] && exit 0

# --- Drift detected, rebuild ---

# Emit a list of bare wikilinks
emit_files() {
    while IFS= read -r f; do
        [ -z "$f" ] && continue
        echo "- [[$f]]"
    done
}

# Rebuild index
{
    echo "# Brain"
    for section in architecture vision principles delegation codebase; do
        files=$(echo "$disk" | grep "^${section}\(/\|$\)" || true)
        [ -z "$files" ] && continue
        header="$(echo "${section:0:1}" | tr '[:lower:]' '[:upper:]')${section:1}"
        printf '\n## %s\n' "$header"
        echo "$files" | emit_files
    done

    # Standalone sections (not in a subdirectory group)
    for standalone in audits; do
        files=$(echo "$disk" | grep "^${standalone}" || true)
        [ -z "$files" ] && continue
        header="$(echo "${standalone:0:1}" | tr '[:lower:]' '[:upper:]')${standalone:1}"
        printf '\n## %s\n' "$header"
        echo "$files" | emit_files
    done

    # Anything not covered above, so no note is ever silently dropped
    other=$(echo "$disk" \
        | grep -v -E "^(architecture|vision|principles|delegation|codebase|audits)(/|$)" \
        | grep -v -E "^todos$" || true)
    if [ -n "$other" ]; then
        printf '\n## Other\n'
        echo "$other" | emit_files
    fi

    # Backlog
    if echo "$disk" | grep -q "^todos$"; then
        printf '\n## Backlog\n'
        echo "- [[todos]]"
    fi

    # Plans are maintained in their own index — just link to it
    if [ -f "${BRAIN_DIR}/plans/index.md" ]; then
        printf '\n## Plans\n'
        echo "- [[plans/index]]"
    fi

    # Archived plans — link to their index if it exists
    if [ -f "${BRAIN_DIR}/archive/plans/index.md" ]; then
        printf '\n## Archived Plans\n'
        echo "- [[archive/plans/index]]"
    fi
    echo ""
} > "$INDEX"
