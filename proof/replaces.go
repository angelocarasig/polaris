package proof

import (
	"fmt"
	"strings"
)

// MetaReplaces is the meta key naming earlier items of the same order an
// item replaces: one ID or a list. A replaced item stays in the manifest,
// but the PR body shows only what replaced it, as when a note is rewritten
// or a run is registered again with its counts.
const MetaReplaces = "replaces"

// Replaces is the item IDs meta says the item replaces.
func Replaces(meta map[string]any) []string {
	var out []string
	switch v := meta[MetaReplaces].(type) {
	case string:
		if id := strings.TrimSpace(v); id != "" {
			out = append(out, id)
		}
	case []any:
		for _, e := range v {
			if s, ok := e.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
	}
	return out
}

// Replaced is the set of item IDs a later item of items replaces.
func Replaced(items []ProofItem) map[string]bool {
	out := map[string]bool{}
	for _, item := range items {
		for _, id := range Replaces(item.Meta) {
			out[id] = true
		}
	}
	return out
}

// checkReplaces refuses meta whose replaces names an item items lacks.
func checkReplaces(meta map[string]any, items []ProofItem) error {
	if v, ok := meta[MetaReplaces]; ok {
		switch v.(type) {
		case string, []any:
		default:
			return fmt.Errorf("proof meta %s is neither an item ID nor a list of them", MetaReplaces)
		}
	}
	known := map[string]bool{}
	for _, item := range items {
		known[item.ID] = true
	}
	for _, id := range Replaces(meta) {
		if !known[id] {
			return fmt.Errorf("proof meta %s: no item %q in this order's proof", MetaReplaces, id)
		}
	}
	return nil
}
