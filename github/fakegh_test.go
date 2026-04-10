package github

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeGH is a #!/bin/sh stand-in for gh. It appends each invocation's argv to
// a log (arguments separated by \037, one invocation per line), saves stdin
// for "pr comment", and runs the test-supplied case body to choose output.
type fakeGH struct {
	t      *testing.T
	dir    string
	bin    string
	log    string
	stdin  string
	client *Client
}

// newFakeGH writes a fake gh whose behaviour is the given `case "$*" in` arms.
// Arms can use $TESTDATA to cat files from github/testdata.
func newFakeGH(t *testing.T, caseArms string) *fakeGH {
	t.Helper()
	dir := t.TempDir()
	testdata, err := filepath.Abs("testdata")
	if err != nil {
		t.Fatalf("abs testdata: %v", err)
	}
	f := &fakeGH{
		t:     t,
		dir:   dir,
		bin:   filepath.Join(dir, "gh"),
		log:   filepath.Join(dir, "gh.log"),
		stdin: filepath.Join(dir, "gh.stdin"),
	}
	script := `#!/bin/sh
for a in "$@"; do printf '%s\037' "$a" >> "$FAKE_GH_LOG"; done
printf '\n' >> "$FAKE_GH_LOG"
case "$*" in
  "pr comment "*) cat > "$FAKE_GH_STDIN" ;;
esac
case "$*" in
` + caseArms + `
  *) exit 0 ;;
esac
`
	writeFile(t, f.bin, script)
	chmodExec(t, f.bin)
	f.client = &Client{
		Bin: f.bin,
		Dir: dir,
		Env: []string{
			"PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH"),
			"FAKE_GH_LOG=" + f.log,
			"FAKE_GH_STDIN=" + f.stdin,
			"TESTDATA=" + testdata,
		},
	}
	return f
}

// calls returns each logged invocation's argv.
func (f *fakeGH) calls() [][]string {
	f.t.Helper()
	data, err := os.ReadFile(f.log)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		f.t.Fatalf("read fake gh log: %v", err)
	}
	var out [][]string
	for _, line := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
		if line == "" {
			continue
		}
		out = append(out, strings.Split(strings.TrimSuffix(line, "\037"), "\037"))
	}
	return out
}

// onlyCall asserts exactly one invocation with the given argv.
func (f *fakeGH) onlyCall(want ...string) {
	f.t.Helper()
	calls := f.calls()
	if len(calls) != 1 {
		f.t.Fatalf("gh calls = %q, want exactly one", calls)
	}
	assertArgs(f.t, calls[0], want)
}

func (f *fakeGH) noCalls() {
	f.t.Helper()
	if calls := f.calls(); len(calls) != 0 {
		f.t.Fatalf("gh calls = %q, want none", calls)
	}
}

func assertArgs(t *testing.T, got, want []string) {
	t.Helper()
	if strings.Join(got, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("args mismatch\n got: %q\nwant: %q", got, want)
	}
}

// writeFile and chmodExec follow e2e/helpers_test.go.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func chmodExec(t *testing.T, path string) {
	t.Helper()
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatalf("chmod %s: %v", path, err)
	}
}
