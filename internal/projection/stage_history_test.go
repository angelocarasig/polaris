package projection

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/internal/mode"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/internal/statever"
)

// projectOrder projects a state holding only order and returns its stages.
func projectOrder(t *testing.T, order state.OrderNode) []StageProjection {
	t.Helper()
	st := state.State{
		Orders:        map[string]state.OrderNode{order.OrderID: order},
		SchemaVersion: statever.Current,
		LastEventID:   "1",
	}
	return mustProject(t, st, mode.ModeState{}).SnapshotView.Orders[0].Stages
}

func loadALE9Order(t *testing.T) state.OrderNode {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "ale-9-order.json"))
	if err != nil {
		t.Fatalf("read ALE-9 fixture: %v", err)
	}
	var order state.OrderNode
	if err := json.Unmarshal(data, &order); err != nil {
		t.Fatalf("decode ALE-9 fixture: %v", err)
	}
	return order
}

func intPtr(i int) *int { return &i }

func mustTime(t *testing.T, raw string) time.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		t.Fatalf("parse time %q: %v", raw, err)
	}
	return parsed.UTC()
}

// TestProjectALE9StageHistory projects ALE-9's stages as canonical state
// holds them: verify-ios failed at commit, a verify-ios stage that never
// ran was marked completed, and a third verify-ios ran after a restart
// cleared its first attempt. Every stage that ran links its session, and
// the two verify-ios stages before the last fold into its row.
func TestProjectALE9StageHistory(t *testing.T) {
	stages := projectOrder(t, loadALE9Order(t))

	type row struct {
		SessionID    string
		SupersededBy *int
	}
	got := make([]row, 0, len(stages))
	for _, stage := range stages {
		got = append(got, row{stage.SessionID, stage.SupersededBy})
	}
	want := []row{
		{"ale-9-63474b4a-20261129-094311-497bd1", nil},
		{"ale-9-63474b4a-20261129-094624-f721b4", intPtr(3)},
		{"", intPtr(3)},
		{"ale-9-63474b4a-20261130-070758-5e98f5", nil},
		{"ale-9-63474b4a-20261130-070839-eb381d", nil},
		{"ale-9-63474b4a-20261130-071307-c1c5a3", nil},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("stage rows = %+v, want %+v", got, want)
	}

	wantEarlier := []AttemptProjection{
		{
			AttemptID:   "ALE-9-1-attempt-0",
			SessionID:   "ale-9-63474b4a-20261129-094624-f721b4",
			Status:      string(state.AttemptFailed),
			StartedAt:   mustTime(t, "2026-11-29T20:46:24.046112+11:00"),
			CompletedAt: mustTime(t, "2026-11-29T21:05:37.806708+11:00"),
			Error:       "commit stage: stage changes in worktree ale-9-63474b4a: exit status 1: The following paths are ignored by one of your .gitignore files:\n.polaris",
		},
		{
			AttemptID:   "ALE-9-2-attempt-0",
			SessionID:   "ale-9-63474b4a-20261129-100637-bed537",
			Status:      string(state.AttemptFailed),
			StartedAt:   mustTime(t, "2026-11-29T21:06:37.153063+11:00"),
			CompletedAt: mustTime(t, "2026-11-30T18:07:56.293306+11:00"),
			Error:       "restart cleared stale dispatch",
		},
	}
	if got := stages[3].EarlierAttempts; !reflect.DeepEqual(got, wantEarlier) {
		t.Fatalf("verify-ios earlier attempts = %+v, want %+v", got, wantEarlier)
	}
	for i, stage := range stages {
		if i != 3 && len(stage.EarlierAttempts) > 0 {
			t.Errorf("stage %d earlier attempts = %+v, want none", i, stage.EarlierAttempts)
		}
	}
}

// TestProjectStageSupersession covers which stages fold into a later one:
// only a stage that did not finish a run, followed by a stage with the same
// task key in the same review round.
func TestProjectStageSupersession(t *testing.T) {
	ran := func(index int, key string, status state.StageLifecycleStatus, round int) state.StageNode {
		attempt := state.AttemptStatus(status)
		if status == state.StagePending {
			return state.StageNode{StageIndex: index, TaskKey: key, Status: status, ReviewRound: round}
		}
		return state.StageNode{StageIndex: index, TaskKey: key, Status: status, ReviewRound: round, Attempts: []state.AttemptNode{
			{AttemptID: key + "-a", SessionID: key + "-s", Status: attempt},
		}}
	}
	tests := []struct {
		name   string
		stages []state.StageNode
		want   []*int
	}{
		{
			name:   "failed stage re-run by a pending retry",
			stages: []state.StageNode{ran(0, "execute", state.StageFailed, 0), ran(1, "execute", state.StagePending, 0)},
			want:   []*int{intPtr(1), nil},
		},
		{
			name: "completed stage whose only attempt failed re-run later",
			stages: []state.StageNode{
				{StageIndex: 0, TaskKey: "verify-ios", Status: state.StageCompleted, Attempts: []state.AttemptNode{{AttemptID: "a", Status: state.AttemptFailed}}},
				ran(1, "verify-ios", state.StageCompleted, 0),
			},
			want: []*int{intPtr(1), nil},
		},
		{
			name:   "skipped stage re-run later",
			stages: []state.StageNode{{StageIndex: 0, TaskKey: "verify-ios", Status: state.StageSkipped}, ran(1, "verify-ios", state.StageCompleted, 0)},
			want:   []*int{intPtr(1), nil},
		},
		{
			name: "completed stage run again after review stays its own row",
			stages: []state.StageNode{
				ran(0, "execute", state.StageCompleted, 0), ran(1, "quality", state.StageCompleted, 0), ran(2, "execute", state.StageRunning, 0),
			},
			want: []*int{nil, nil, nil},
		},
		{
			name:   "failed stage in an earlier review round stays in its round",
			stages: []state.StageNode{ran(0, "verify-ios", state.StageFailed, 0), ran(1, "verify-ios", state.StagePending, 1)},
			want:   []*int{nil, nil},
		},
		{
			name:   "failed stage with no retry stays",
			stages: []state.StageNode{ran(0, "execute", state.StageFailed, 0), ran(1, "quality", state.StagePending, 0)},
			want:   []*int{nil, nil},
		},
		{
			name: "chain of failures folds into the last run",
			stages: []state.StageNode{
				ran(0, "execute", state.StageFailed, 0), ran(1, "execute", state.StageFailed, 0), ran(2, "execute", state.StageCompleted, 0),
			},
			want: []*int{intPtr(2), intPtr(2), nil},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stages := projectOrder(t, state.OrderNode{OrderID: "o", Status: state.OrderActive, Stages: tt.stages})
			got := make([]*int, 0, len(stages))
			for _, stage := range stages {
				got = append(got, stage.SupersededBy)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("superseded_by = %v, want %v", derefAll(got), derefAll(tt.want))
			}
		})
	}
}

func derefAll(ptrs []*int) []int {
	out := make([]int, 0, len(ptrs))
	for _, p := range ptrs {
		if p == nil {
			out = append(out, -1)
			continue
		}
		out = append(out, *p)
	}
	return out
}
