package proof

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func jsonMeta(t *testing.T, raw string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatalf("decode meta: %v", err)
	}
	return m
}

func TestCheckShotMeta(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, meta, wantErr string
	}{
		{"none", `{}`, ""},
		{"dirty only", `{"dirty":true}`, ""},
		{"main side", `{"screen":"Loading","group":"Reader","side":"main","commit":"65f2c6d1b29192673d8070a1b096c1503351b583"}`, ""},
		{"branch side with verdict", `{"screen":"Loading","group":"Reader","side":"branch","result":"minor-difference","note":"The shimmer is at another point."}`, ""},
		{"sequence step", `{"screen":"Chapter 8 to 9","group":"Long strip","step":2}`, ""},
		{"no screen", `{"side":"main"}`, "no screen"},
		{"neither side nor step", `{"screen":"Loading"}`, "neither side nor step"},
		{"bad side", `{"screen":"Loading","side":"left"}`, `side "left"`},
		{"step zero", `{"screen":"Strip","step":0}`, "whole number"},
		{"fractional step", `{"screen":"Strip","step":1.5}`, "whole number"},
		{"step as text", `{"screen":"Strip","step":"1"}`, "whole number"},
		{"bad result", `{"screen":"Loading","side":"branch","result":"same"}`, `result "same"`},
		{"two-line note", `{"screen":"Loading","side":"branch","note":"one\ntwo"}`, "more than one line"},
		{"long note", `{"screen":"Loading","side":"branch","note":"` + strings.Repeat("x", MaxShotNote+1) + `"}`, "one short sentence"},
		{"short commit", `{"screen":"Loading","side":"main","commit":"65f2"}`, "not a commit SHA"},
		{"screen not text", `{"screen":3,"side":"main"}`, "not a string"},
		{"performance pair", `{"screen":"Cover strip, idle 20 s","group":"Time Profiler","side":"branch","section":"performance","result":"changed","note":"CPU drops to thin ticks."}`, ""},
		{"performance step", `{"screen":"Cover strip","step":1,"section":"performance"}`, "has no side"},
		{"unknown section", `{"screen":"Loading","side":"main","section":"perf"}`, `section "perf" is not "performance"`},
		{"section not text", `{"screen":"Loading","side":"main","section":true}`, "section is not a string"},
		{"section alone", `{"section":"performance"}`, "no screen"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckShotMeta(jsonMeta(t, tt.meta))
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("CheckShotMeta = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("CheckShotMeta = %v, want an error saying %q", err, tt.wantErr)
			}
		})
	}
}

func TestCheckTestsMeta(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, meta, wantErr string
	}{
		{"counts only", `{"passed":3,"failed":0}`, ""},
		{"ui row", `{"group":"ui","name":"ScreenMapReader*","passed":52,"failed":0,"note":"Compared with main"}`, ""},
		{"app check", `{"group":"app","name":"Add a Note save","check":"fail","note":"Note is lost after Save."}`, ""},
		{"bad group", `{"group":"integration","passed":3,"failed":0}`, `group "integration"`},
		{"bad check", `{"check":"ok"}`, `check "ok"`},
		{"name not text", `{"name":1,"passed":3,"failed":0}`, "not a string"},
		// tester-4 on ALE-4 registered a run with no meta, and its row
		// in the PR body had no counts.
		{"no counts", `{}`, "no passed count"},
		{"no failed count", `{"passed":1550}`, "no failed count"},
		{"count not a number", `{"passed":"1550","failed":0}`, "no passed count"},
		{"count not whole", `{"passed":1.5,"failed":0}`, "no passed count"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckTestsMeta(jsonMeta(t, tt.meta))
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("CheckTestsMeta = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("CheckTestsMeta = %v, want an error saying %q", err, tt.wantErr)
			}
		})
	}
}

// TestAddChecksReplaces accepts replaces naming earlier items of the order
// and refuses one naming an item it lacks.
func TestAddChecksReplaces(t *testing.T) {
	t.Parallel()
	md := writeFile(t, filepath.Join(t.TempDir(), "note.md"), "**Note**\n\n- a point\n")
	dir := t.TempDir()
	first, err := Add(AddRequest{Dir: dir, Source: md, Kind: KindQuality, Title: "Note"})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if _, err := Add(AddRequest{Dir: dir, Source: md, Kind: KindQuality, Title: "Note", Meta: map[string]any{"replaces": "p-missing"}}); err == nil ||
		!strings.Contains(err.Error(), `no item "p-missing"`) {
		t.Fatalf("Add replacing a missing item = %v, want a refusal naming it", err)
	}
	second, err := Add(AddRequest{Dir: dir, Source: md, Kind: KindQuality, Title: "Note", Meta: map[string]any{"replaces": []any{first.ID}}})
	if err != nil {
		t.Fatalf("Add replacing %s: %v", first.ID, err)
	}
	m, err := Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	if replaced := Replaced(m.Items); !replaced[first.ID] || replaced[second.ID] {
		t.Fatalf("Replaced = %v, want %s alone", replaced, first.ID)
	}
}

// TestAddChecksQualitySection takes a summary note and refuses another
// section on a note.
func TestAddChecksQualitySection(t *testing.T) {
	t.Parallel()
	md := writeFile(t, filepath.Join(t.TempDir(), "summary.md"), "The wall now moves in the render server.\n")
	dir := t.TempDir()
	if _, err := Add(AddRequest{Dir: dir, Source: md, Kind: KindQuality, Title: "Summary", Meta: map[string]any{"section": "intro"}}); err == nil {
		t.Fatal("Add of a note with an unknown section succeeded")
	}
	item, err := Add(AddRequest{Dir: dir, Source: md, Kind: KindQuality, Title: "Summary", Meta: map[string]any{"section": SectionSummary}})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if !IsSummary(item) {
		t.Fatalf("stored item %+v is not a summary note", item)
	}
}

func TestAddChecksShotAndTestsMeta(t *testing.T) {
	t.Parallel()
	png := writeFile(t, filepath.Join(t.TempDir(), "shot.png"), "png")
	md := writeFile(t, filepath.Join(t.TempDir(), "tests.md"), "# Tests\n")
	dir := t.TempDir()
	if _, err := Add(AddRequest{Dir: dir, Source: png, Kind: KindScreenshot, Title: "Loading", Meta: map[string]any{"screen": "Loading"}}); err == nil ||
		!strings.Contains(err.Error(), "neither side nor step") {
		t.Fatalf("Add with a half-made shot = %v, want a refusal", err)
	}
	if _, err := Add(AddRequest{Dir: dir, Source: md, Kind: KindTests, Title: "Tests", Meta: map[string]any{"group": "e2e"}}); err == nil {
		t.Fatal("Add with an unknown test group succeeded")
	}
	item, err := Add(AddRequest{Dir: dir, Source: png, Kind: KindScreenshot, Title: "Loading",
		Meta: map[string]any{"screen": "Loading", "group": "Reader", "step": 2}})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if got := ReadShotMeta(item.Meta); got.Step != 2 || got.Screen != "Loading" || got.Group != "Reader" {
		t.Fatalf("stored shot meta = %#v, want step 2 of Loading in Reader", got)
	}
}
