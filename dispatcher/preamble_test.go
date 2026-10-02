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
	// Delivery sessions keep no project brain: code is the record, and the
	// chronicler turns lessons into checks.
	if strings.Contains(strings.ToLower(preamble), "brain") {
		t.Fatalf("preamble still points agents at a brain:\n%s", preamble)
	}
	for _, expected := range []string{
		".polaris/todos.md",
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
