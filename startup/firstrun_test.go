package startup

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/angelocarasig/polaris/config"
)

func TestEnsureProjectStructureFreshDirectory(t *testing.T) {
	dir := t.TempDir()
	var buf bytes.Buffer

	if err := EnsureProjectStructure(dir, &buf); err != nil {
		t.Fatalf("EnsureProjectStructure: %v", err)
	}

	// Verify the .polaris/state runtime directory exists
	info, err := os.Stat(filepath.Join(dir, ".polaris", "state"))
	if err != nil {
		t.Fatalf("directory .polaris/state not created: %v", err)
	}
	if !info.IsDir() {
		t.Fatal(".polaris/state is not a directory")
	}

	// Verify brain/ is NOT created
	if _, err := os.Stat(filepath.Join(dir, "brain")); err == nil {
		t.Fatal("brain/ should not be created by EnsureProjectStructure")
	}

	// Verify skills/ and proof/flows/ are created
	for _, sub := range []string{"skills", filepath.Join("proof", "flows")} {
		info, err := os.Stat(filepath.Join(dir, ".polaris", sub))
		if err != nil {
			t.Fatalf("directory .polaris/%s not created: %v", sub, err)
		}
		if !info.IsDir() {
			t.Fatalf(".polaris/%s is not a directory", sub)
		}
	}

	// Verify the legacy root config is NOT created
	if _, err := os.Stat(filepath.Join(dir, ".polaris.toml")); err == nil {
		t.Fatal("legacy .polaris.toml should not be created")
	}

	// Verify .polaris/.gitignore ignores state/ and worktrees/
	ignore, err := os.ReadFile(filepath.Join(dir, ".polaris", ".gitignore"))
	if err != nil {
		t.Fatalf("file .polaris/.gitignore not created: %v", err)
	}
	if string(ignore) != "state/\nworktrees/\n" {
		t.Fatalf(".polaris/.gitignore = %q, want state/ and worktrees/ lines", ignore)
	}

	// Verify .polaris/config.toml exists with expected content
	data, err := os.ReadFile(filepath.Join(dir, ".polaris", "config.toml"))
	if err != nil {
		t.Fatalf("file .polaris/config.toml not created: %v", err)
	}
	if !strings.Contains(string(data), `mode = "supervised"`) {
		t.Fatalf(".polaris/config.toml missing expected content, got:\n%s", data)
	}
	if strings.Contains(string(data), "[skills]") {
		t.Fatalf(".polaris/config.toml should have no [skills] section, got:\n%s", data)
	}

	// Verify generated config is parseable
	parsed, err := config.Parse(data)
	if err != nil {
		t.Fatalf("generated config did not parse: %v", err)
	}
	if parsed.Routing.Defaults.Model != "claude-opus-5-5" {
		t.Fatalf("routing.defaults.model = %q, want claude-opus-5-5", parsed.Routing.Defaults.Model)
	}

	// Verify welcome message was printed
	output := buf.String()
	if !strings.Contains(output, "Polaris initialized") {
		t.Fatalf("expected welcome message on first run, got:\n%s", output)
	}
	if !strings.Contains(output, "INSTALL.md") {
		t.Fatalf("welcome message should mention INSTALL.md, got:\n%s", output)
	}
	want := "Created .polaris/skills/, .polaris/proof/flows/, .polaris/config.toml and .polaris/.gitignore."
	if !strings.Contains(output, want) {
		t.Fatalf("welcome message should list every created path %q, got:\n%s", want, output)
	}
}

// TestEnsureProjectStructureExistingConfigReportsOnlyCreated checks that a
// project with a config.toml gets no welcome, only a line naming the paths
// actually created, and that its config is untouched.
func TestEnsureProjectStructureExistingConfigReportsOnlyCreated(t *testing.T) {
	dir := t.TempDir()
	polarisDir := filepath.Join(dir, ".polaris")
	if err := os.MkdirAll(polarisDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	const existing = "mode = \"auto\"\n"
	for name, content := range map[string]string{"config.toml": existing, ".gitignore": "state/\n"} {
		if err := os.WriteFile(filepath.Join(polarisDir, name), []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	var buf bytes.Buffer
	if err := EnsureProjectStructure(dir, &buf); err != nil {
		t.Fatalf("EnsureProjectStructure: %v", err)
	}
	if got, want := buf.String(), "Created .polaris/skills/ and .polaris/proof/flows/.\n"; got != want {
		t.Fatalf("output = %q, want %q", got, want)
	}
	data, err := os.ReadFile(filepath.Join(polarisDir, "config.toml"))
	if err != nil || string(data) != existing {
		t.Fatalf("config.toml = %q, %v; want it untouched", data, err)
	}

	// Only the runtime state/ missing, as on a fresh clone: nothing to say.
	if err := os.RemoveAll(filepath.Join(polarisDir, "state")); err != nil {
		t.Fatalf("remove state: %v", err)
	}
	buf.Reset()
	if err := EnsureProjectStructure(dir, &buf); err != nil {
		t.Fatalf("second run: %v", err)
	}
	if buf.Len() != 0 {
		t.Fatalf("output after recreating state/ = %q, want none", buf.String())
	}
}

func TestEnsureProjectStructureIdempotent(t *testing.T) {
	dir := t.TempDir()
	var buf bytes.Buffer

	// First run
	if err := EnsureProjectStructure(dir, &buf); err != nil {
		t.Fatalf("first run: %v", err)
	}
	if !strings.Contains(buf.String(), "Polaris initialized") {
		t.Fatal("expected welcome message on first run")
	}

	// Second run
	buf.Reset()
	if err := EnsureProjectStructure(dir, &buf); err != nil {
		t.Fatalf("second run: %v", err)
	}

	// No output on second run (nothing created)
	if buf.Len() != 0 {
		t.Fatalf("expected no output on idempotent run, got:\n%s", buf.String())
	}
}

func TestEnsureProjectStructureRecreatesDeletedDirectory(t *testing.T) {
	dir := t.TempDir()
	var buf bytes.Buffer

	if err := EnsureProjectStructure(dir, &buf); err != nil {
		t.Fatalf("first run: %v", err)
	}

	// Delete a required directory
	if err := os.RemoveAll(filepath.Join(dir, ".polaris")); err != nil {
		t.Fatalf("remove .polaris/: %v", err)
	}

	// Re-run should recreate it and show the welcome again
	buf.Reset()
	if err := EnsureProjectStructure(dir, &buf); err != nil {
		t.Fatalf("second run: %v", err)
	}
	if !strings.Contains(buf.String(), "Polaris initialized") {
		t.Fatalf("expected welcome message after directory deletion, got:\n%s", buf.String())
	}

	info, err := os.Stat(filepath.Join(dir, ".polaris", "state"))
	if err != nil {
		t.Fatalf(".polaris/state/ not recreated: %v", err)
	}
	if !info.IsDir() {
		t.Fatal(".polaris/state/ is not a directory after recreation")
	}
}
