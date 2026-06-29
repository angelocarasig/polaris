package snapshot

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/internal/projection"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/loop"
	"github.com/angelocarasig/polaris/tracker"
)

func TestLoadSnapshotBacklogListsIssuesWithoutOrders(t *testing.T) {
	t.Parallel()
	runtimeDir := t.TempDir()
	mise := `{"backlog":[
		{"id":"1","title":"Ordered by ID","state":"in_progress"},
		{"id":"ENG-2","title":"Ordered by tracker key","state":"in_review"},
		{"id":"3","title":"Waiting","state":"todo","labels":["polaris","ui"],"priority":2,"blocked_by":["1"],"url":"https://t/3"},
		{"id":"","title":"No key","state":"todo"},
		{"id":"4","title":"Also waiting","state":"todo"}
	]}`
	if err := os.WriteFile(filepath.Join(runtimeDir, "mise.json"), []byte(mise), 0o644); err != nil {
		t.Fatal(err)
	}
	loopState := loop.LoopState{
		Projection: projection.SnapshotView{
			Orders: []projection.OrderProjection{
				{ID: "1", Status: string(state.OrderActive)},
				{
					ID:       "order-2",
					Status:   string(state.OrderInReview),
					Delivery: &state.OrderDeliveryNode{Tracker: state.TrackerRef{Key: "ENG-2"}},
				},
			},
		},
	}

	snap, err := LoadSnapshot(runtimeDir, time.Now(), loopState)
	if err != nil {
		t.Fatalf("LoadSnapshot: %v", err)
	}
	want := []IssueView{
		{
			Key: "3", Title: "Waiting", State: "todo", URL: "https://t/3",
			Labels: []string{"polaris", "ui"}, BlockedBy: []string{"1"}, Priority: 2,
		},
		{Key: "4", Title: "Also waiting", State: "todo"},
	}
	if !reflect.DeepEqual(snap.Backlog, want) {
		t.Errorf("backlog = %+v, want %+v", snap.Backlog, want)
	}
}

func TestUnorderedBacklogIgnoresCancelledOrders(t *testing.T) {
	t.Parallel()
	issues := []tracker.Issue{
		{Key: "1", Title: "Cancelled by ID", State: tracker.IssueTodo},
		{Key: "ENG-2", Title: "Cancelled by tracker key", State: tracker.IssueTodo},
		{Key: "3", Title: "Failed", State: tracker.IssueInProgress},
		{Key: "4", Title: "Completed", State: tracker.IssueTodo},
	}
	orders := []projection.OrderProjection{
		{ID: "1", Status: string(state.OrderCancelled)},
		{
			ID:       "order-2",
			Status:   string(state.OrderCancelled),
			Delivery: &state.OrderDeliveryNode{Tracker: state.TrackerRef{Key: "ENG-2"}},
		},
		{ID: "3", Status: string(state.OrderFailed)},
		{ID: "4", Status: string(state.OrderCompleted)},
	}

	got := unorderedBacklog(issues, orders)
	want := []IssueView{
		{Key: "1", Title: "Cancelled by ID", State: "todo"},
		{Key: "ENG-2", Title: "Cancelled by tracker key", State: "todo"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("backlog = %+v, want %+v", got, want)
	}
}

func TestLoadSnapshotBacklogEmptyWithoutMise(t *testing.T) {
	t.Parallel()
	snap, err := LoadSnapshot(t.TempDir(), time.Now(), loop.LoopState{})
	if err != nil {
		t.Fatalf("LoadSnapshot: %v", err)
	}
	if snap.Backlog == nil || len(snap.Backlog) != 0 {
		t.Errorf("backlog = %#v, want empty and non-nil", snap.Backlog)
	}
}

func TestOrderCompletedAt(t *testing.T) {
	t.Parallel()
	t0 := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	stages := []projection.StageProjection{
		{TaskKey: "execute", CompletedAt: t0},
		{TaskKey: "land", CompletedAt: t0.Add(2 * time.Hour)},
		{TaskKey: "reflect", CompletedAt: t0.Add(time.Hour)},
		{TaskKey: "cancelled-before-start"},
	}
	cases := []struct {
		status state.OrderLifecycleStatus
		want   time.Time
	}{
		{state.OrderCompleted, t0.Add(2 * time.Hour)},
		{state.OrderFailed, t0.Add(2 * time.Hour)},
		{state.OrderCancelled, t0.Add(2 * time.Hour)},
		{state.OrderActive, time.Time{}},
		{state.OrderInReview, time.Time{}},
		{state.OrderLanding, time.Time{}},
		{state.OrderPending, time.Time{}},
	}
	for _, tc := range cases {
		order := projection.OrderProjection{ID: "o", Status: string(tc.status), Stages: stages}
		if got := orderCompletedAt(order); !got.Equal(tc.want) {
			t.Errorf("%s: completed_at = %v, want %v", tc.status, got, tc.want)
		}
	}
	if got := orderCompletedAt(projection.OrderProjection{Status: string(state.OrderCompleted)}); !got.IsZero() {
		t.Errorf("completed order with no stages: completed_at = %v, want zero", got)
	}
}
