package proof

import "fmt"

// SectionSummary is the meta section of a quality note that is the PR
// body's Summary: what the change did and why, written by the driver once
// the work is proven. Without one, the Summary is the order's rationale.
const SectionSummary = "summary"

// IsSummary reports whether item is a summary note.
func IsSummary(item ProofItem) bool {
	return item.Kind == KindQuality && metaSection(item.Meta) == SectionSummary
}

// checkQualityMeta refuses a quality note whose section is not the summary.
func checkQualityMeta(meta map[string]any) error {
	if section := metaSection(meta); section != "" && section != SectionSummary {
		return fmt.Errorf("quality meta section %q unsupported; the one section a note may set is %q", section, SectionSummary)
	}
	return nil
}

func metaSection(meta map[string]any) string {
	s, _ := meta["section"].(string)
	return s
}
