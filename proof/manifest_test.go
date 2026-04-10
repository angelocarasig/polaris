package proof

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/internal/lockfile"
)

func writeFile(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAddCopiesMediaAndAppends(t *testing.T) {
	t.Parallel()
	src := writeFile(t, filepath.Join(t.TempDir(), "Demo.PNG"), "png-bytes")
	dir := filepath.Join(t.TempDir(), "proof", "order-1")
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.FixedZone("x", 3600))

	item, err := Add(AddRequest{
		Dir: dir, OrderID: "order-1", Source: src, Kind: KindScreenshot,
		Title: "Login", Caption: "after", Stage: "execute", SHA: "abc123",
		Meta: map[string]any{"dirty": true}, Now: now,
	})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if !strings.HasPrefix(item.ID, "p-") || item.File != item.ID+".png" {
		t.Fatalf("item id/file = %q/%q, want p-…/<id>.png", item.ID, item.File)
	}
	got, err := os.ReadFile(filepath.Join(dir, item.File))
	if err != nil || string(got) != "png-bytes" {
		t.Fatalf("copied media = %q, %v", got, err)
	}

	m, err := Read(dir)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if m.OrderID != "order-1" || len(m.Items) != 1 {
		t.Fatalf("manifest = %+v, want order-1 with one item", m)
	}
	it := m.Items[0]
	if it.Kind != KindScreenshot || it.Title != "Login" || it.Caption != "after" ||
		it.Stage != "execute" || it.SHA != "abc123" || it.Meta["dirty"] != true {
		t.Fatalf("stored item = %+v", it)
	}
	if !it.CreatedAt.Equal(now) || it.CreatedAt.Location() != time.UTC {
		t.Fatalf("CreatedAt = %v, want %v in UTC", it.CreatedAt, now)
	}
}

func TestAddConcurrentKeepsEveryItem(t *testing.T) {
	t.Parallel()
	srcDir := t.TempDir()
	dir := filepath.Join(t.TempDir(), "order-1")
	const n = 8

	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := range n {
		src := writeFile(t, filepath.Join(srcDir, fmt.Sprintf("shot-%d.png", i)), fmt.Sprintf("img-%d", i))
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := Add(AddRequest{Dir: dir, OrderID: "order-1", Source: src, Kind: KindScreenshot, Title: fmt.Sprintf("shot %d", i)})
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("Add: %v", err)
		}
	}

	m, err := Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Items) != n {
		t.Fatalf("manifest has %d items, want %d", len(m.Items), n)
	}
	titles := map[string]bool{}
	for _, it := range m.Items {
		titles[it.Title] = true
		if _, err := os.Stat(filepath.Join(dir, it.File)); err != nil {
			t.Fatalf("media for %s: %v", it.ID, err)
		}
	}
	if len(titles) != n {
		t.Fatalf("distinct titles = %d, want %d", len(titles), n)
	}
}

// Not parallel: it shortens the package-level lockTimeout.
func TestAddTimesOutWhileLockHeld(t *testing.T) {
	orig := lockTimeout
	lockTimeout = 100 * time.Millisecond
	t.Cleanup(func() { lockTimeout = orig })

	dir := t.TempDir()
	held, err := lockfile.TryLock(filepath.Join(dir, lockFile))
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()

	src := writeFile(t, filepath.Join(t.TempDir(), "a.md"), "# a")
	_, err = Add(AddRequest{Dir: dir, OrderID: "o", Source: src, Kind: KindDocs, Title: "a"})
	if !errors.Is(err, ErrLockTimeout) {
		t.Fatalf("Add err = %v, want ErrLockTimeout", err)
	}
}

func TestAddRejectsInvalidRequest(t *testing.T) {
	t.Parallel()
	src := writeFile(t, filepath.Join(t.TempDir(), "a.png"), "x")
	cases := map[string]AddRequest{
		"bad kind": {Dir: t.TempDir(), Source: src, Kind: "gif", Title: "t"},
		"no title": {Dir: t.TempDir(), Source: src, Kind: KindScreenshot, Title: "  "},
		"no dir":   {Source: src, Kind: KindScreenshot, Title: "t"},
	}
	for name, req := range cases {
		if _, err := Add(req); err == nil {
			t.Errorf("%s: Add succeeded, want error", name)
		}
	}
}

func TestReadMissingManifestIsEmpty(t *testing.T) {
	t.Parallel()
	m, err := Read(filepath.Join(t.TempDir(), "nope"))
	if err != nil {
		t.Fatal(err)
	}
	if m.Items == nil || len(m.Items) != 0 {
		t.Fatalf("Items = %#v, want empty non-nil slice", m.Items)
	}
}

func sizedFile(t *testing.T, name string, size int64) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(size); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestValidateSourceSizeLimit(t *testing.T) {
	t.Parallel()
	for _, kind := range []Kind{KindVideo, KindScreenshot} {
		if err := ValidateSource(kind, sizedFile(t, "at-limit.bin", MaxMediaBytes)); err != nil {
			t.Errorf("%s at limit: %v", kind, err)
		}
		err := ValidateSource(kind, sizedFile(t, "over.bin", MaxMediaBytes+1))
		if err == nil {
			t.Fatalf("%s over limit: no error", kind)
		}
		if !strings.Contains(err.Error(), "ffmpeg") {
			t.Errorf("%s over-limit error lacks ffmpeg hint: %v", kind, err)
		}
	}
	// tests results have no size cap.
	if err := ValidateSource(KindTests, sizedFile(t, "results.json", MaxMediaBytes+1)); err != nil {
		t.Errorf("tests over media limit: %v", err)
	}
}

func TestValidateSourceMarkdownKinds(t *testing.T) {
	t.Parallel()
	for _, kind := range []Kind{KindDocs, KindQuality} {
		if err := ValidateSource(kind, writeFile(t, filepath.Join(t.TempDir(), "notes.md"), "# n")); err != nil {
			t.Errorf("%s with .md: %v", kind, err)
		}
		if err := ValidateSource(kind, writeFile(t, filepath.Join(t.TempDir(), "notes.txt"), "n")); err == nil {
			t.Errorf("%s with .txt: no error", kind)
		}
	}
}

func TestValidateSourceMissingOrDir(t *testing.T) {
	t.Parallel()
	if err := ValidateSource(KindTests, filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Error("missing file: no error")
	}
	if err := ValidateSource(KindTests, t.TempDir()); err == nil {
		t.Error("directory: no error")
	}
}

func TestParseKind(t *testing.T) {
	t.Parallel()
	for _, k := range Kinds {
		if got, err := ParseKind(string(k)); err != nil || got != k {
			t.Errorf("ParseKind(%q) = %q, %v", k, got, err)
		}
	}
	if _, err := ParseKind("image"); err == nil {
		t.Error("ParseKind(image): no error")
	}
}
