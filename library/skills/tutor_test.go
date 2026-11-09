package skills_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestTutorInstructionsHoldNoCode runs the teacher's instructions check on
// instructions that describe each change, and on the ways ALE-1's teachers
// handed their students code instead: a Swift block to paste, a cp from
// the teacher's drafts, a source file in the teacher's folder, a shared
// /tmp lease file, the teacher's own simulator, and no run of the order's
// verify.sh.
func TestTutorInstructionsHoldNoCode(t *testing.T) {
	clean := "# WU1\n\n## Step 1: split `AutoAdvancer.step` into `advance(to:)`\n\n" +
		"File `Aletheia/Reader/Engine/AutoAdvancer.swift`. Add `func advance(to time: TimeInterval)` after `setInterval(_:)`: " +
		"it does nothing until started, then fires once per interval elapsed since the last call. " +
		"Copy the shape of `AutoScroller.advance(to:)` in `Aletheia/Reader/Engine/AutoScroller.swift:48-70`.\n\n" +
		"Check:\n\n```sh\npolaris job run --name step1 -- xcodebuild test -only-testing:Tests/AutoAdvancerTests > \"$POLARIS_SCRATCH/step1.log\"\n" +
		"polaris job wait step1\n```\n\nCommit: `refactor: split the advancer step`\n\n" +
		"## Step 2: verify\n\nRun the order's verify.sh as a job, as the learn skill says, and report its total line.\n"
	tests := []struct {
		name, instructions, wantErr string
	}{
		{"describes each change", clean, ""},
		{"a swift block", strings.Replace(clean, "Check:\n", "```swift\nfunc advance(to time: TimeInterval) {\n    guard isRunning else { return }\n}\n```\n\nCheck:\n", 1),
			"a ```swift block: instructions hold no code"},
		{"an untagged block", strings.Replace(clean, "Check:\n", "```\nlet x = 1\n```\n\nCheck:\n", 1), "a ``` block"},
		{"copies drafts in", strings.Replace(clean, "polaris job wait step1\n", "cp $DRAFTS/Aletheia/Reader/Engine/FrameClock.swift Aletheia/Reader/Engine/\npolaris job wait step1\n", 1),
			"copies, moves or patches files in"},
		{"applies a patch", strings.Replace(clean, "polaris job wait step1\n", "git apply ../teacher.diff\npolaris job wait step1\n", 1),
			"copies, moves or patches files in"},
		{"writes a source file", strings.Replace(clean, "polaris job wait step1\n", "printf 'x' > Aletheia/Reader/Engine/FrameClock.swift\npolaris job wait step1\n", 1),
			"writes a source file"},
		{"a source file in an agent's folder", strings.Replace(clean, "AutoScroller.swift:48-70", "/state/orders/ALE-1/agents/teacher-3/files/ReaderSources.swift", 1),
			"a source file in an agent's folder"},
		{"a shared /tmp path", strings.Replace(clean, "\"$POLARIS_SCRATCH/step1.log\"", "/tmp/ale1-student-test.log", 1), "a /tmp path"},
		{"the teacher's simulator", strings.Replace(clean, "xcodebuild test", "xcodebuild test -destination id=20D43D75-1A2B-4C3D-8E9F-0123456789AB", 1),
			"a simulator UDID"},
		{"a lease id", strings.Replace(clean, "polaris job wait step1\n", "polaris sim release \"$(jq -r .lease_id lease.json)\"\npolaris job wait step1\n", 1),
			"a lease id"},
		{"no verify.sh", strings.Replace(clean, "the order's verify.sh", "the tests", 1), "no step runs the order's verify.sh"},
		{"an unclosed block", clean + "```sh\npolaris job wait step1\n", "never closed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "instructions.md")
			if err := os.WriteFile(path, []byte(tt.instructions), 0o644); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("sh", filepath.Join("tutor", "scripts", "check-instructions.sh"), path)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			err := cmd.Run()
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("check-instructions.sh: %v\n%s", err, stderr.String())
				}
				return
			}
			if err == nil || !strings.Contains(stderr.String(), tt.wantErr) {
				t.Fatalf("check-instructions.sh = %v, %q; want a failure saying %q", err, stderr.String(), tt.wantErr)
			}
		})
	}
}
