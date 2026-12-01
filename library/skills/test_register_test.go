package skills_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestTestProofRegister checks register.sh passes the results to polaris
// proof add as a tests item with a summary title, and a Meta file that
// places the run in the PR body's tests table.
func TestTestProofRegister(t *testing.T) {
	f := newFakePolaris(t, false)
	input, err := filepath.Abs(filepath.Join("test", "testdata", "gotest", "input"))
	if err != nil {
		t.Fatal(err)
	}
	if _, stderr, err := runTestProof(t, f, "/work/calc", "gotest.sh", "--from-json", input); err != nil {
		t.Fatalf("gotest.sh: %v\n%s", err, stderr)
	}
	if _, stderr, err := runTestProof(t, f, "/work/calc", "register.sh"); err != nil {
		t.Fatalf("register.sh: %v\n%s", err, stderr)
	}
	calls, err := os.ReadFile(f.calls)
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(f.state, "test-proof", "ord-1")
	want := "proof add " + filepath.Join(work, "tests.md") + " --kind tests" +
		" --title Tests: 3 passed, 3 failed, 1 skipped --meta-json " + filepath.Join(work, "tests.meta.json") + "\n"
	if string(calls) != want {
		t.Fatalf("polaris calls:\n%q\nwant:\n%q", calls, want)
	}
	var meta map[string]any
	data, err := os.ReadFile(filepath.Join(work, "tests.meta.json"))
	if err != nil || json.Unmarshal(data, &meta) != nil || meta["group"] != "unit" || meta["name"] != "Full suite" || meta["passed"] != 3.0 {
		t.Fatalf("tests meta = %s, %v; want the results in the unit group as the full suite", data, err)
	}
	if _, stderr, err := runTestProof(t, f, "/work/calc", "register.sh", "--group", "ui", "--name", "`ReaderUITests`"); err != nil {
		t.Fatalf("register.sh --group ui: %v\n%s", err, stderr)
	}
	data, _ = os.ReadFile(filepath.Join(work, "tests.meta.json"))
	if json.Unmarshal(data, &meta) != nil || meta["group"] != "ui" || meta["name"] != "`ReaderUITests`" {
		t.Fatalf("tests meta = %s; want the ui group and the given name", data)
	}
	if _, _, err := runTestProof(t, f, "/work/calc", "register.sh", "--group", "e2e"); err == nil {
		t.Fatal("register.sh --group e2e succeeded")
	}
}
