package cli

import (
	"strings"
	"testing"
)

func TestVersionFlagPrintsCanonicalVersionString(t *testing.T) {
	root := NewRootCmd(Build{Version: "v9.9.9\n"})
	root.SetArgs([]string{"--version"})

	out := captureStdout(t, func() {
		if err := root.Execute(); err != nil {
			t.Fatalf("--version: %v", err)
		}
	})
	if got := strings.TrimSpace(out); got != "v9.9.9" {
		t.Fatalf("version output = %q, want %q", got, "v9.9.9")
	}
}
