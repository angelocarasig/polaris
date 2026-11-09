package server

import (
	"path/filepath"
	"testing"
)

// TestRuntimeWatchSkipsScratchAndBuildOutput keeps the snapshot watcher
// off agents' scratch and build output. kqueue holds a descriptor per
// watched file, and ALE-4's scratch derived data (250,000 files) ran the
// server out of descriptors at startup.
func TestRuntimeWatchSkipsScratchAndBuildOutput(t *testing.T) {
	runtime := "/state"
	tests := []struct {
		path string
		skip bool
	}{
		{"/state/orders/ALE-4/agents/teacher-1/scratch", true},
		{"/state/orders/ALE-4/agents/teacher-1/scratch/verify/dd/Build/Products", true},
		{"/state/orders/ALE-4/stages/0/scratch/jobs/build", true},
		{"/state/derived/ALE-4/pilot-1", true},
		{"/state/orders/ALE-4/agents/tester-1/out/results.xcresult", true},
		{"/state/orders/ALE-4/agents/teacher-1", false},
		{"/state/orders/ALE-4", false},
		{"/state/sessions/ale-4-x", false},
		{"/state/proof/ALE-4", false},
	}
	for _, tt := range tests {
		if got := underUnwatchedDir(runtime, filepath.FromSlash(tt.path)); got != tt.skip {
			t.Errorf("underUnwatchedDir(%s) = %v, want %v", tt.path, got, tt.skip)
		}
	}
}
