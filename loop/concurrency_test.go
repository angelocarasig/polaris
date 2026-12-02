package loop

import (
	"testing"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/mise"
)

// TestSchedulerTakesNoTicketSlot counts only tickets toward
// max_concurrency: with a limit of 2 and the scheduler running, two tickets
// fit, as the user set it; before, the scheduler took one of the slots.
func TestSchedulerTakesNoTicketSlot(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Concurrency.MaxConcurrency = 2
	l := &Loop{config: cfg, cooks: cookTracker{activeCooksByOrder: map[string]*cookHandle{
		scheduleOrderID: {},
		"ALE-5":         {},
	}}}
	if l.atMaxConcurrency() {
		t.Fatal("at max with the scheduler and one ticket, limit 2")
	}
	l.cooks.activeCooksByOrder["ALE-6"] = &cookHandle{}
	if !l.atMaxConcurrency() {
		t.Fatal("not at max with two tickets running, limit 2")
	}
}

// TestPlanCountsTicketsOnly gives the scheduler's busy stage its slot back
// when planning, so a pending ticket dispatches beside two running ones at a
// limit of 3.
func TestPlanCountsTicketsOnly(t *testing.T) {
	busy := func(id string) state.OrderNode {
		return state.OrderNode{OrderID: id, Status: state.OrderActive,
			Stages: []state.StageNode{{StageIndex: 0, TaskKey: "drive", Kind: state.StageKindDrive, Status: state.StageRunning}}}
	}
	pending := state.OrderNode{OrderID: "ALE-7", Status: state.OrderActive,
		Stages: []state.StageNode{{StageIndex: 0, TaskKey: "drive", Kind: state.StageKindDrive, Status: state.StagePending}}}
	l := &Loop{canonicalLoaded: true, canonical: state.State{Orders: map[string]state.OrderNode{
		scheduleOrderID: busy(scheduleOrderID), "ALE-5": busy("ALE-5"), "ALE-6": busy("ALE-6"), "ALE-7": pending,
	}}}
	candidates, err := l.planCycleSpawns(mise.Brief{}, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) != 1 || candidates[0].OrderID != "ALE-7" {
		t.Fatalf("candidates = %+v, want ALE-7 to dispatch as the third ticket", candidates)
	}
}
