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
		"conventional commit",
	} {
		if !strings.Contains(preamble, expected) {
			t.Fatalf("preamble missing %q", expected)
		}
	}
}
