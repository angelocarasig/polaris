package proof

import (
	"reflect"
	"testing"
	"time"
)

func TestSupersededBySHAGroup(t *testing.T) {
	t.Parallel()
	t0 := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	items := []ProofItem{
		{ID: "shot-a1", Kind: KindScreenshot, Stage: "verify-ios", SHA: "aaaaaaa", CreatedAt: t0},
		{ID: "shot-a2", Kind: KindScreenshot, Stage: "verify-ios", SHA: "aaaaaaa", CreatedAt: t0},
		{ID: "tests-a", Kind: KindTests, Stage: "test-proof", SHA: "aaaaaaa", CreatedAt: t0},
		{ID: "shot-b1", Kind: KindScreenshot, Stage: "verify-ios", SHA: "bbbbbbb", CreatedAt: t0.Add(time.Hour)},
		{ID: "shot-b2", Kind: KindScreenshot, Stage: "verify-ios", SHA: "bbbbbbb", CreatedAt: t0.Add(time.Hour)},
	}
	got := Superseded(items, StageStarts{})
	want := []bool{true, true, false, false, false}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("superseded = %v, want %v", got, want)
	}
}

func TestSupersededSameSHARetry(t *testing.T) {
	t.Parallel()
	t0 := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	firstRun := t0.Add(time.Minute)
	retryStart := t0.Add(10 * time.Minute)
	retryRun := t0.Add(11 * time.Minute)

	type entry struct {
		id   string
		kind Kind
		at   time.Time
	}
	cases := []struct {
		name    string
		entries []entry
		want    map[string]bool // id -> superseded
	}{
		{
			name: "retry registered proof",
			entries: []entry{
				{"old-shot1", KindScreenshot, firstRun},
				{"old-shot2", KindScreenshot, firstRun},
				{"new-shot1", KindScreenshot, retryRun},
				{"new-shot2", KindScreenshot, retryRun},
			},
			want: map[string]bool{"old-shot1": true, "old-shot2": true, "new-shot1": false, "new-shot2": false},
		},
		{
			name: "retry still running",
			entries: []entry{
				{"old-shot1", KindScreenshot, firstRun},
				{"old-shot2", KindScreenshot, firstRun},
			},
			want: map[string]bool{"old-shot1": false, "old-shot2": false},
		},
		{
			name: "retry registered another kind only",
			entries: []entry{
				{"old-video", KindVideo, firstRun},
				{"old-shot", KindScreenshot, firstRun},
				{"new-video", KindVideo, retryRun},
			},
			want: map[string]bool{"old-video": true, "old-shot": false, "new-video": false},
		},
	}
	for _, tc := range cases {
		items := make([]ProofItem, 0, len(tc.entries))
		for _, e := range tc.entries {
			items = append(items, ProofItem{ID: e.id, Kind: e.kind, Stage: "verify-ios", SHA: "abc1234", CreatedAt: e.at})
		}
		got := Superseded(items, StageStarts{"verify-ios": retryStart})
		for i, item := range items {
			if got[i] != tc.want[item.ID] {
				t.Errorf("%s: %s superseded = %v, want %v", tc.name, item.ID, got[i], tc.want[item.ID])
			}
		}
	}
}

func TestStageStartsNoteKeepsLatest(t *testing.T) {
	t.Parallel()
	t0 := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	starts := StageStarts{}
	starts.Note("verify-ios", t0.Add(time.Hour))
	starts.Note("verify-ios", t0)
	starts.Note("", t0)
	starts.Note("land", time.Time{})
	want := StageStarts{"verify-ios": t0.Add(time.Hour)}
	if !reflect.DeepEqual(starts, want) {
		t.Errorf("starts = %v, want %v", starts, want)
	}
}
