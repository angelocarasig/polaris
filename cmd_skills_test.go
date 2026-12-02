package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/angelocarasig/polaris/config"
)

func TestSkillsListRespectsPrecedence(t *testing.T) {
	project := t.TempDir()
	user := t.TempDir()

	mustMkdirAll(t, filepath.Join(project, "review"))
	mustWriteFile(t, filepath.Join(project, "review", "SKILL.md"), "# review")
	mustMkdirAll(t, filepath.Join(user, "review"))
	mustMkdirAll(t, filepath.Join(user, "debug"))
	mustWriteFile(t, filepath.Join(user, "debug", "SKILL.md"), "# debug")

	app := &App{
		Config: config.Config{
			Skills: config.SkillsConfig{Paths: []string{project, user}},
		},
	}

	output := captureStdout(t, func() {
		err := runSkillsList(app)
		if err != nil {
			t.Fatalf("runSkillsList: %v", err)
		}
	})

	if !strings.Contains(output, "review\t"+project+"\ttrue\t") {
		t.Fatalf("expected project review skill in output: %q", output)
	}
	if !strings.Contains(output, "debug\t"+user+"\ttrue\t") {
		t.Fatalf("expected user debug skill in output: %q", output)
	}
	if strings.Contains(output, "review\t"+user+"\t") {
		t.Fatalf("expected user review skill to be shadowed: %q", output)
	}
}

// TestSkillsPathPrintsTheResolvedFolder prints the folder a skill resolves
// to, first match winning as everywhere else, so a skill's script can find
// another skill's scripts without guessing where skills live.
func TestSkillsPathPrintsTheResolvedFolder(t *testing.T) {
	project := t.TempDir()
	library := writeLibrary(t, "test", "chronicle")
	mustMkdirAll(t, filepath.Join(project, "test"))
	mustWriteFile(t, filepath.Join(project, "test", "SKILL.md"), "---\nname: test\n---\n")
	app := &App{Config: config.Config{Skills: config.SkillsConfig{Paths: []string{project, library}}}}

	var out strings.Builder
	if err := runSkillsPath(app, "test", &out); err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(project, "test") + "\n"; out.String() != want {
		t.Fatalf("path = %q, want the project's %q", out.String(), want)
	}
	out.Reset()
	if err := runSkillsPath(app, "chronicle", &out); err != nil || out.String() != filepath.Join(library, "chronicle")+"\n" {
		t.Fatalf("path = %q, %v; want the library's chronicle", out.String(), err)
	}
	if err := runSkillsPath(app, "astrology", io.Discard); err == nil || !strings.Contains(err.Error(), "skill astrology not found") {
		t.Fatalf("unknown skill: %v, want it named as not found", err)
	}
}

// writeLibrary creates a skills library with the named skills, plus a stray
// file and a folder without SKILL.md that install must skip.
func writeLibrary(t *testing.T, names ...string) string {
	t.Helper()
	lib := t.TempDir()
	for _, name := range names {
		mustMkdirAll(t, filepath.Join(lib, name))
		mustWriteFile(t, filepath.Join(lib, name, "SKILL.md"), "---\nname: "+name+"\ndescription: test\n---\n")
	}
	mustWriteFile(t, filepath.Join(lib, "skills_test.go"), "package skills_test\n")
	mustMkdirAll(t, filepath.Join(lib, "notaskill"))
	return lib
}

func TestSkillsInstallLinksAndIsIdempotent(t *testing.T) {
	lib := writeLibrary(t, "execute", "schedule")
	dest := filepath.Join(t.TempDir(), ".polaris", "skills")

	var out strings.Builder
	if err := runSkillsInstall(&out, lib, dest); err != nil {
		t.Fatalf("install: %v", err)
	}
	for _, name := range []string{"execute", "schedule"} {
		target, err := os.Readlink(filepath.Join(dest, name))
		if err != nil {
			t.Fatalf("readlink %s: %v", name, err)
		}
		if target != filepath.Join(lib, name) || !filepath.IsAbs(target) {
			t.Fatalf("%s links to %q, want absolute %q", name, target, filepath.Join(lib, name))
		}
		if !strings.Contains(out.String(), "linked "+filepath.Join(dest, name)+" -> "+target) {
			t.Fatalf("output does not report %s: %q", name, out.String())
		}
	}
	for _, skipped := range []string{"notaskill", "skills_test.go"} {
		if _, err := os.Lstat(filepath.Join(dest, skipped)); !os.IsNotExist(err) {
			t.Fatalf("%s was linked: %v", skipped, err)
		}
	}

	before, err := os.ReadDir(dest)
	if err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := runSkillsInstall(&out, lib, dest); err != nil {
		t.Fatalf("second install: %v", err)
	}
	if strings.Contains(out.String(), "linked /") || !strings.Contains(out.String(), "0 linked, 2 already linked") {
		t.Fatalf("second install output = %q, want nothing newly linked", out.String())
	}
	after, err := os.ReadDir(dest)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) {
		t.Fatalf("second install changed %s: %d entries, then %d", dest, len(before), len(after))
	}

	infos, err := (&App{Config: config.Config{Skills: config.SkillsConfig{Paths: []string{dest}}}}).SkillResolver().List()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(infos) != 2 {
		t.Fatalf("resolved %d linked skills, want 2: %#v", len(infos), infos)
	}
}

// TestSkillsInstallRemovesLinksToDeletedSkills prunes what an earlier
// install left behind: a link it made into the library whose skill folder
// was deleted since (as phase 7 deleted execute) is removed, and reported.
// A dead link into somewhere else and the user's own folders are not its
// own, and stay.
func TestSkillsInstallRemovesLinksToDeletedSkills(t *testing.T) {
	lib := writeLibrary(t, "execute", "schedule")
	dest := filepath.Join(t.TempDir(), ".polaris", "skills")
	var out strings.Builder
	if err := runSkillsInstall(&out, lib, dest); err != nil {
		t.Fatalf("install: %v", err)
	}
	if err := os.RemoveAll(filepath.Join(lib, "execute")); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(dest, "elsewhere")
	if err := os.Symlink(filepath.Join(t.TempDir(), "gone"), foreign); err != nil {
		t.Fatal(err)
	}
	mine := filepath.Join(dest, "mine")
	mustMkdirAll(t, mine)
	mustWriteFile(t, filepath.Join(mine, "SKILL.md"), "# mine")

	out.Reset()
	if err := runSkillsInstall(&out, lib, dest); err != nil {
		t.Fatalf("second install: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dest, "execute")); !os.IsNotExist(err) {
		t.Fatalf("the link to the deleted execute skill is still there: %v", err)
	}
	if want := "removed " + filepath.Join(dest, "execute"); !strings.Contains(out.String(), want) {
		t.Fatalf("output = %q, want it to report %q", out.String(), want)
	}
	if !strings.Contains(out.String(), "1 removed") {
		t.Fatalf("output = %q, want the count of removed links", out.String())
	}
	for _, kept := range []string{foreign, mine, filepath.Join(dest, "schedule")} {
		if _, err := os.Lstat(kept); err != nil {
			t.Fatalf("%s was removed: %v", kept, err)
		}
	}
}

// TestSkillsInstallLinksGroupedSkills links the skills inside a group
// folder, one without a SKILL.md such as official, under their own names,
// and removes the link once a grouped skill is deleted.
func TestSkillsInstallLinksGroupedSkills(t *testing.T) {
	lib := writeLibrary(t, "schedule")
	axe := filepath.Join(lib, "official", "axe")
	mustMkdirAll(t, axe)
	mustWriteFile(t, filepath.Join(axe, "SKILL.md"), "---\nname: axe\ndescription: test\n---\n")
	dest := filepath.Join(t.TempDir(), ".polaris", "skills")

	var out strings.Builder
	if err := runSkillsInstall(&out, lib, dest); err != nil {
		t.Fatalf("install: %v", err)
	}
	if target, err := os.Readlink(filepath.Join(dest, "axe")); err != nil || target != axe {
		t.Fatalf("axe links to %q (%v), want %q", target, err, axe)
	}
	if _, err := os.Lstat(filepath.Join(dest, "official")); !os.IsNotExist(err) {
		t.Fatalf("the official group was linked as a skill: %v", err)
	}

	if err := os.RemoveAll(axe); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := runSkillsInstall(&out, lib, dest); err != nil {
		t.Fatalf("second install: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dest, "axe")); !os.IsNotExist(err) {
		t.Fatalf("the link to the deleted axe skill is still there: %v", err)
	}
}

// TestSkillsInstallRefusesDuplicateNames refuses a grouped skill named like
// a top-level one: both would link to the same name.
func TestSkillsInstallRefusesDuplicateNames(t *testing.T) {
	lib := writeLibrary(t, "schedule")
	dup := filepath.Join(lib, "official", "schedule")
	mustMkdirAll(t, dup)
	mustWriteFile(t, filepath.Join(dup, "SKILL.md"), "---\nname: schedule\ndescription: test\n---\n")

	var out strings.Builder
	err := runSkillsInstall(&out, lib, filepath.Join(t.TempDir(), "skills"))
	if err == nil || !strings.Contains(err.Error(), "are both named schedule") {
		t.Fatalf("install error = %v, want a duplicate name refusal", err)
	}
}

func TestSkillsInstallRefusesConflicts(t *testing.T) {
	cases := map[string]func(t *testing.T, link string){
		"real folder": func(t *testing.T, link string) {
			mustMkdirAll(t, link)
			mustWriteFile(t, filepath.Join(link, "SKILL.md"), "# mine")
		},
		"other link": func(t *testing.T, link string) {
			if err := os.Symlink(t.TempDir(), link); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			lib := writeLibrary(t, "execute", "schedule")
			dest := t.TempDir()
			setup(t, filepath.Join(dest, "schedule"))

			var out strings.Builder
			err := runSkillsInstall(&out, lib, dest)
			if err == nil || !strings.Contains(err.Error(), filepath.Join(dest, "schedule")) {
				t.Fatalf("err = %v, want a conflict naming %s", err, filepath.Join(dest, "schedule"))
			}
			if _, statErr := os.Lstat(filepath.Join(dest, "execute")); !os.IsNotExist(statErr) {
				t.Fatalf("install linked execute despite the conflict: %v", statErr)
			}
		})
	}
}

func TestSkillsInstallCommandUsesHomeAndProjectLibrary(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := legacyProject(t)
	if err := os.Remove(filepath.Join(dir, ".polaris.toml")); err != nil {
		t.Fatal(err)
	}
	mustMkdirAll(t, filepath.Join(dir, ".polaris"))
	mustWriteFile(t, filepath.Join(dir, ".polaris", "config.toml"), "")
	mustMkdirAll(t, filepath.Join(dir, "library", "skills", "reflect"))
	mustWriteFile(t, filepath.Join(dir, "library", "skills", "reflect", "SKILL.md"), "---\nname: reflect\ndescription: test\n---\n")

	if err := executeRoot(t, dir, "skills", "install"); err != nil {
		t.Fatalf("skills install: %v", err)
	}
	target, err := os.Readlink(filepath.Join(home, ".polaris", "skills", "reflect"))
	if err != nil {
		t.Fatalf("readlink: %v", err)
	}
	if want := filepath.Join(dir, "library", "skills", "reflect"); target != want {
		t.Fatalf("link target = %q, want %q", target, want)
	}

	// With the default skill paths, skills list resolves the library skill
	// through the ~/.polaris/skills link.
	var listErr error
	output := captureStdout(t, func() { listErr = executeRoot(t, dir, "skills", "list") })
	if listErr != nil {
		t.Fatalf("skills list: %v", listErr)
	}
	shared := filepath.Join(home, ".polaris", "skills")
	if want := "reflect\t" + shared + "\ttrue\t" + filepath.Join(shared, "reflect") + "\n"; !strings.Contains(output, want) {
		t.Fatalf("skills list = %q, want line %q", output, want)
	}
}

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()

	originalStdout := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	os.Stdout = w
	t.Cleanup(func() {
		os.Stdout = originalStdout
	})

	fn()

	if err := w.Close(); err != nil {
		t.Fatalf("close write pipe: %v", err)
	}

	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("read captured stdout: %v", err)
	}
	if err := r.Close(); err != nil {
		t.Fatalf("close read pipe: %v", err)
	}
	return string(out)
}

func mustMkdirAll(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
}

func mustWriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}
