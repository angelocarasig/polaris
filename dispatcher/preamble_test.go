package dispatcher

import (
	"strings"
	"testing"
)

func TestBuildSessionPreamble(t *testing.T) {
	preamble := buildSessionPreamble()
	if !strings.HasPrefix(preamble, "# Polaris Context") {
		t.Fatal("preamble should start with # Polaris Context")
	}
	for _, expected := range []string{
		".polaris/todos.md",
		".polaris/brain/",
		"lives only in the main checkout",
		"polaris proof add",
		"exactly one line, `<type>: <subject>`",
		"at most 71 characters",
		"no Co-Authored-By, no Generated with lines",
		"this overrides any default to add them",
		"`ai-attribution` skill",
	} {
		if !strings.Contains(preamble, expected) {
			t.Fatalf("preamble missing %q", expected)
		}
	}
}
