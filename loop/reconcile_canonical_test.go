package loop

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/internal/projection"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/internal/statever"
	"github.com/angelocarasig/polaris/internal/taskreg"
	loopruntime "github.com/angelocarasig/polaris/runtime"
	"github.com/angelocarasig/polaris/skill"
)

// restartFixture is a project directory holding the files a previous loop
// process left behind: a canonical snapshot plus its projections.
type restartFixture struct {
	projectDir string
	runtimeDir string
	ordersPath string
	registry   taskreg.Registry
}

// newRestartFixture writes s as the canonical snapshot, with orders.json and
// pending-review.json projected from it the way a running loop writes them.
func newRestartFixture(t *testing.T, s state.State) restartFixture {
	t.Helper()
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(filepath.Join(runtimeDir, "sessions"), 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}
	if s.SchemaVersion == 0 {
		s.SchemaVersion = statever.Current
	}
	if s.Mode == "" {
		s.Mode = state.RunModeAuto
	}
	snapshot := reducer.BuildSnapshot(s, reducer.NewEffectLedger(), time.Now().UTC())
	if err := reducer.WriteSnapshotAtomic(filepath.Join(runtimeDir, "state.snapshot.json"), snapshot); err != nil {
		t.Fatalf("write snapshot: %v", err)
	}
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	if err := writeOrdersAtomic(ordersPath, projection.LegacyOrdersFile(s)); err != nil {
		t.Fatalf("write orders: %v", err)
	}
	f := restartFixture{
		projectDir: projectDir,
		runtimeDir: runtimeDir,
		ordersPath: ordersPath,
		registry:   testLoopRegistry(),
	}
	seed := f.newLoop()
	seed.canonical = s
	seed.canonicalLoaded = true
	if err := seed.writePendingReview(); err != nil {
		t.Fatalf("write pending review: %v", err)
	}
	return f
}

// newLoop returns a fresh loop over the fixture, as a restarted process
// would construct it: nothing loaded yet.
func (f restartFixture) newLoop() *Loop {
	return New(f.projectDir, "polaris", config.DefaultConfig(), Dependencies{
		Runtimes:   map[string]loopruntime.Runtime{"process": newMockRuntime()},
		Worktree:   &fakeWorktree{},
		Adapter:    &fakeAdapterRunner{},
		Mise:       &fakeMise{},
		Monitor:    fakeMonitor{},
		Registry:   f.registry,
		Now:        time.Now,
		OrdersFile: f.ordersPath,
	})
}

// restart constructs a fresh loop over the fixture and runs startup
// reconciliation.
func (f restartFixture) restart(t *testing.T) *Loop {
	t.Helper()
	l := f.newLoop()
	if err := l.reconcile(context.Background()); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	return l
}

func (f restartFixture) readSnapshot(t *testing.T) state.State {
	t.Helper()
	snapshot, err := reducer.ReadSnapshot(filepath.Join(f.runtimeDir, "state.snapshot.json"))
	if err != nil {
		t.Fatalf("read snapshot: %v", err)
	}
	return snapshot.State
}

func liveScheduleNode(sequence int) state.OrderNode {
	return state.OrderNode{
		OrderID:  scheduleOrderID,
		Sequence: sequence,
		Title:    "scheduling tasks based on your backlog",
		Status:   state.OrderPending,
		Stages: []state.StageNode{
			{StageIndex: 0, TaskKey: "schedule", Skill: "schedule", Runtime: "process", Status: state.StagePending},
		},
	}
}

func TestReconcileRestartKeepsReviewStage(t *testing.T) {
	f := newRestartFixture(t, state.State{
		Orders: map[string]state.OrderNode{
			scheduleOrderID: liveScheduleNode(0),
			"rev": {OrderID: "rev", Sequence: 1, Title: "review me", Status: state.OrderActive, Stages: []state.StageNode{
				{StageIndex: 0, TaskKey: "execute", Skill: "execute", Runtime: "process", Status: state.StageCompleted},
				{StageIndex: 1, TaskKey: "reflect", Skill: "reflect", Runtime: "process", Status: state.StageReview, Attempts: []state.AttemptNode{
					{AttemptID: "rev-1", SessionID: "sess-rev", Status: state.AttemptCompleted, WorktreeName: "rev-1-reflect"},
				}},
			}},
			"run": {OrderID: "run", Sequence: 2, Title: "was running", Status: state.OrderActive, Stages: []state.StageNode{
				{StageIndex: 0, TaskKey: "execute", Skill: "execute", Runtime: "process", Status: state.StageRunning, Attempts: []state.AttemptNode{
					{AttemptID: "run-0", SessionID: "sess-run", Status: state.AttemptRunning},
				}},
			}},
		},
		PendingReviews: map[string]state.PendingReviewNode{
			"rev": {OrderID: "rev", StageIndex: 1, TaskKey: "reflect", WorktreeName: "rev-1-reflect", SessionID: "sess-rev", Reason: "supervised"},
		},
		LastEventID: "40",
	})

	l := f.restart(t)

	for name, got := range map[string]state.State{"in memory": l.canonical, "snapshot": f.readSnapshot(t)} {
		t.Run(name, func(t *testing.T) {
			rev := got.Orders["rev"]
			if rev.Status != state.OrderActive {
				t.Errorf("review order status = %q, want active", rev.Status)
			}
			if rev.Stages[1].Status != state.StageReview {
				t.Errorf("review stage status = %q, want review", rev.Stages[1].Status)
			}
			review, ok := got.PendingReviews["rev"]
			if !ok {
				t.Fatal("pending review for rev was dropped")
			}
			if review.StageIndex != 1 || review.WorktreeName != "rev-1-reflect" || review.SessionID != "sess-rev" {
				t.Errorf("pending review = %+v, want stage 1 on rev-1-reflect/sess-rev", review)
			}

			run := got.Orders["run"]
			if run.Status != state.OrderPending || run.Stages[0].Status != state.StagePending {
				t.Errorf("stale order = %q/%q, want pending/pending", run.Status, run.Stages[0].Status)
			}
			attempt := run.Stages[0].Attempts[0]
			if attempt.Status != state.AttemptFailed || attempt.Error != staleDispatchReason {
				t.Errorf("stale attempt = %+v, want failed with %q", attempt, staleDispatchReason)
			}
		})
	}

	items, err := ReadPendingReview(f.runtimeDir)
	if err != nil {
		t.Fatalf("read pending review: %v", err)
	}
	if len(items) != 1 || items[0].OrderID != "rev" || items[0].StageIndex != 1 {
		t.Fatalf("pending-review.json items = %+v, want rev stage 1", items)
	}
	if _, ok := l.cooks.pendingReview["rev"]; !ok {
		t.Fatal("in-memory pending review index lost rev")
	}
}

func TestReconcileArchivesFailedOrderOnce(t *testing.T) {
	f := newRestartFixture(t, state.State{
		Orders: map[string]state.OrderNode{
			scheduleOrderID: liveScheduleNode(0),
			"broken": {OrderID: "broken", Sequence: 1, Title: "broken thing", Status: state.OrderFailed, Stages: []state.StageNode{
				{StageIndex: 0, TaskKey: "execute", Runtime: "process", Status: state.StageFailed},
			}},
			"delivered": {OrderID: "delivered", Sequence: 2, Title: "pr order", Status: state.OrderFailed,
				Delivery: &state.OrderDeliveryNode{Branch: "polaris/delivered"},
				Stages: []state.StageNode{
					{StageIndex: 0, TaskKey: "execute", Runtime: "process", Status: state.StageFailed},
				}},
		},
		LastEventID: "5",
	})

	first := f.restart(t)
	if len(first.reconciledFailures) != 1 || first.reconciledFailures[0].OrderID != "broken" {
		t.Fatalf("first restart failures = %+v, want only broken", first.reconciledFailures)
	}
	if got := first.reconciledFailures[0]; got.Title != "broken thing" || got.TaskKey != "execute" || got.Reason != "stage execute failed" {
		t.Fatalf("failure summary = %+v", got)
	}
	snap := f.readSnapshot(t)
	if _, ok := snap.Orders["broken"]; ok {
		t.Fatal("archived order still in snapshot")
	}
	if got := snap.Orders["delivered"]; got.Status != state.OrderFailed || got.Delivery == nil {
		t.Fatalf("delivery order = %+v, want kept failed with its delivery", got)
	}
	legacy, err := readOrders(f.ordersPath)
	if err != nil {
		t.Fatalf("read orders: %v", err)
	}
	for _, order := range legacy.Orders {
		if order.ID == "broken" {
			t.Fatal("archived order still in orders.json")
		}
	}

	archivedAt := snap.LastEventID
	second := f.restart(t)
	if len(second.reconciledFailures) != 0 {
		t.Fatalf("second restart failures = %+v, want none", second.reconciledFailures)
	}
	if got := f.readSnapshot(t).LastEventID; got != archivedAt {
		t.Fatalf("second restart applied events: last event id %s -> %s", archivedAt, got)
	}
}

func TestReconcileScheduleOrderFromCanonicalState(t *testing.T) {
	t.Run("live canonical schedule is kept", func(t *testing.T) {
		f := newRestartFixture(t, state.State{
			Orders:      map[string]state.OrderNode{scheduleOrderID: liveScheduleNode(0)},
			LastEventID: "9",
		})
		// A stale legacy file without the schedule order must not trigger
		// a second create.
		if err := writeOrdersAtomic(f.ordersPath, OrdersFile{}); err != nil {
			t.Fatalf("write orders: %v", err)
		}
		f.restart(t)
		if got := f.readSnapshot(t).LastEventID; got != "9" {
			t.Fatalf("last event id = %s, want 9 (no events)", got)
		}
	})

	t.Run("failed schedule is replaced", func(t *testing.T) {
		failed := liveScheduleNode(3)
		failed.Status = state.OrderFailed
		failed.Stages[0].Status = state.StageFailed
		f := newRestartFixture(t, state.State{
			Orders:      map[string]state.OrderNode{scheduleOrderID: failed},
			LastEventID: "9",
		})
		l := f.restart(t)
		got := l.canonical.Orders[scheduleOrderID]
		if got.Status != state.OrderPending || got.Stages[0].Status != state.StagePending {
			t.Fatalf("schedule = %q/%q, want pending/pending", got.Status, got.Stages[0].Status)
		}
		if got.Sequence != 3 {
			t.Fatalf("schedule sequence = %d, want 3 (kept)", got.Sequence)
		}
		if len(l.reconciledFailures) != 0 {
			t.Fatalf("schedule order reported as failure: %+v", l.reconciledFailures)
		}
	})

	t.Run("oops bootstrap goes to the front", func(t *testing.T) {
		f := newRestartFixture(t, state.State{
			Orders: map[string]state.OrderNode{
				"work": {OrderID: "work", Sequence: 0, Status: state.OrderPending, Stages: []state.StageNode{
					{StageIndex: 0, TaskKey: "execute", Runtime: "process", Status: state.StagePending},
				}},
			},
			LastEventID: "2",
		})
		f.registry = taskreg.NewFromSkills([]skill.SkillMeta{
			{Name: "execute", Path: "/skills/execute", Frontmatter: skill.Frontmatter{Schedule: "When ready"}},
			{Name: "oops", Path: "/skills/oops", Frontmatter: skill.Frontmatter{Schedule: "On runtime error"}},
		})
		l := f.restart(t)
		if _, ok := l.canonical.Orders[scheduleOrderID]; ok {
			t.Fatal("schedule order created without a schedule task type")
		}
		legacy, err := readOrders(f.ordersPath)
		if err != nil {
			t.Fatalf("read orders: %v", err)
		}
		if len(legacy.Orders) != 2 || legacy.Orders[0].ID != scheduleBootstrapOrderID || legacy.Orders[1].ID != "work" {
			t.Fatalf("orders = %+v, want bootstrap order first, then work", legacy.Orders)
		}
	})
}

func TestEmitEventLoadsCanonicalBeforeApplying(t *testing.T) {
	f := newRestartFixture(t, state.State{
		Orders: map[string]state.OrderNode{
			"keep": {OrderID: "keep", Status: state.OrderPending, Stages: []state.StageNode{
				{StageIndex: 0, TaskKey: "execute", Runtime: "process", Status: state.StagePending},
			}},
		},
		LastEventID: "12",
	})
	l := f.newLoop()
	if l.canonicalLoaded {
		t.Fatal("fresh loop already has canonical state loaded")
	}

	l.emitEvent(ingest.EventDispatchRequested, map[string]any{
		"order_id":    "keep",
		"stage_index": 0,
		"attempt_id":  "keep-0",
	})

	snap := f.readSnapshot(t)
	order, ok := snap.Orders["keep"]
	if !ok {
		t.Fatalf("snapshot lost order keep: %+v", snap.Orders)
	}
	if order.Stages[0].Status != state.StageDispatching {
		t.Fatalf("stage status = %q, want dispatching", order.Stages[0].Status)
	}
	if snap.LastEventID != "13" {
		t.Fatalf("last event id = %s, want 13", snap.LastEventID)
	}
}
