package loop

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	agentwatch "github.com/angelocarasig/polaris/agent"
	"github.com/angelocarasig/polaris/internal/state"
	loopruntime "github.com/angelocarasig/polaris/runtime"
)

// skillLibrary writes a skill library holding only the named skills, as
// the library is after older stage skills were deleted from it.
func skillLibrary(t *testing.T, names ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range names {
		writeIn(t, filepath.Join(dir, name), "SKILL.md",
			"---\nname: "+name+"\ndescription: The "+name+" stage.\nschedule: When an order needs "+name+".\n---\n\nDo it.\n")
	}
	return dir
}

// removeSkills rebuilds h's registry from a library without execute and
// test-proof, the stage skills h's orders were made with, the way a
// running loop does when its skill paths change: the next cycle rebuilds
// the registry and audits the orders.
func (h *externalHarness) removeSkills() {
	h.t.Helper()
	h.l.config.Skills.Paths = []string{skillLibrary(h.t, "schedule", "drive")}
	h.l.registryStale.Store(true)
	if err := h.l.Cycle(context.Background()); err != nil {
		h.t.Fatalf("cycle: %v", err)
	}
	runEffectsUntilIdle(h.t, h.l)
	if _, ok := h.l.registry.ByKey("execute"); ok {
		h.t.Fatal("execute still resolves after the rebuild")
	}
}

// loopEventsLog is the loop's event log.
func (h *externalHarness) loopEventsLog() string {
	data, err := os.ReadFile(filepath.Join(h.l.runtimeDir, "loop-events.ndjson"))
	if err != nil && !os.IsNotExist(err) {
		h.t.Fatal(err)
	}
	return string(data)
}

// TestAuditKeepsOrdersWithNothingLeftToRun is the Aletheia restart:
// ALE-9 was in review with PR #1 open when its stage skills were deleted
// from the library, and the loop dropped it, losing its PR and tracker
// link. An order with no pending stage left (in review, landing) needs no
// skill again: it survives the rebuild's audit, a cycle and a restart
// unchanged, and its tracker issue is never moved.
func TestAuditKeepsOrdersWithNothingLeftToRun(t *testing.T) {
	h := newExternalHarness(t, state.RunModeSupervised)
	h.addOrder("ALE-9", state.OrderInReview, 1)
	h.addOrder("ALE-8", state.OrderLanding, 2)
	before := h.l.canonical.Clone()

	h.removeSkills()

	check := func(when string, orders map[string]state.OrderNode) {
		t.Helper()
		for _, id := range []string{"ALE-9", "ALE-8"} {
			got, ok := orders[id]
			if !ok {
				t.Fatalf("%s: order %s was dropped", when, id)
			}
			want := before.Orders[id]
			if got.Status != want.Status || !reflect.DeepEqual(got.Delivery, want.Delivery) || !reflect.DeepEqual(got.Stages, want.Stages) {
				t.Fatalf("%s: order %s =\n%+v\nwant it unchanged:\n%+v", when, id, got, want)
			}
		}
		if events := h.loopEventsLog(); strings.Contains(events, "order.dropped") || strings.Contains(events, "order.failed") {
			t.Fatalf("%s: loop events =\n%s\nwant no order dropped or failed", when, events)
		}
		if moved := h.tr.transitions; len(moved) != 0 {
			t.Fatalf("%s: tracker transitions = %v, want none", when, moved)
		}
	}
	check("after the rebuild", h.l.canonical.Orders)

	// A restart on the smaller library, and another rebuild after it.
	if err := h.l.persistCanonicalCheckpoint(); err != nil {
		t.Fatal(err)
	}
	rt := newMockRuntime()
	rt.dispatchHook = func(req loopruntime.DispatchRequest) (loopruntime.SessionHandle, error) {
		done := make(chan struct{})
		close(done)
		return exitedSession{&mockSession{id: req.Name + "-id", status: "completed", done: done}}, nil
	}
	deps := h.l.deps
	deps.Runtimes = map[string]loopruntime.Runtime{"process": rt}
	deps.Registry = h.l.registry
	restarted := New(h.l.projectDir, "polaris", h.l.config, deps)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := restarted.Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}
	restarted.registryStale.Store(true)
	if err := restarted.Cycle(context.Background()); err != nil {
		t.Fatalf("cycle after restart: %v", err)
	}
	check("after a restart", restarted.canonical.Orders)
}

// TestAuditFailsADeliveredOrderWhoseNextStageIsGone keeps an order that
// has a branch and a PR when the skill of a stage it has yet to run is
// deleted: it cannot go on, so it fails, saying which skills are missing,
// in the loop's events and the order's log; its delivery stays, so the
// user can restore the skills and requeue it, and its tracker issue is
// not moved.
func TestAuditFailsADeliveredOrderWhoseNextStageIsGone(t *testing.T) {
	h := newExternalHarness(t, state.RunModeSupervised)
	h.addOrder("ALE-10", state.OrderActive, 3)
	order := h.l.canonical.Orders["ALE-10"]
	order.Stages[1].Status = state.StagePending
	order.Stages[1].Attempts = nil
	h.l.canonical.Orders["ALE-10"] = order
	delivery := *order.Delivery

	h.removeSkills()

	got, ok := h.l.canonical.Orders["ALE-10"]
	if !ok {
		t.Fatal("the order with a PR was dropped")
	}
	if got.Status != state.OrderFailed {
		t.Fatalf("status = %q, want failed", got.Status)
	}
	if got.Delivery == nil || got.Delivery.PRNumber != delivery.PRNumber || got.Delivery.Branch != delivery.Branch || got.Delivery.Tracker != delivery.Tracker {
		t.Fatalf("delivery = %+v, want it kept: %+v", got.Delivery, delivery)
	}
	events := h.loopEventsLog()
	if strings.Contains(events, "order.dropped") || !strings.Contains(events, "order.failed") || !strings.Contains(events, "test-proof") {
		t.Fatalf("loop events =\n%s\nwant ALE-10 failed, naming test-proof, and nothing dropped", events)
	}
	logMD, err := os.ReadFile(agentwatch.LogPath(h.l.runtimeDir, "ALE-10"))
	if err != nil || !strings.Contains(string(logMD), "test-proof") || !strings.Contains(string(logMD), "PR #3") {
		t.Fatalf("order log = %q, %v; want the missing skill and the kept PR", logMD, err)
	}
	if moved := h.tr.transitions; len(moved) != 0 {
		t.Fatalf("tracker transitions = %v, want none", moved)
	}
}

// TestAuditDropsANeverStartedOrderWithNoDelivery still drops an order
// that never ran a stage and has no branch or PR, when none of its stages
// resolve: nothing is lost with it.
func TestAuditDropsANeverStartedOrderWithNoDelivery(t *testing.T) {
	h := newExternalHarness(t, state.RunModeSupervised)
	h.l.canonical.Orders["idea"] = state.OrderNode{
		OrderID: "idea",
		Status:  state.OrderPending,
		Stages:  []state.StageNode{{StageIndex: 0, TaskKey: "execute", Skill: "execute", Status: state.StagePending}},
	}

	h.removeSkills()

	if _, ok := h.l.canonical.Orders["idea"]; ok {
		t.Fatal("kept a never-started order none of whose stages resolve")
	}
	if events := h.loopEventsLog(); !strings.Contains(events, `"order.dropped"`) {
		t.Fatalf("loop events =\n%s\nwant idea dropped", events)
	}
}
