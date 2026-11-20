package reducer

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/state"
)

func (s *reviewSequence) mainAdvanced(sha string) {
	s.t.Helper()
	s.apply(ingest.EventMainAdvanced, map[string]any{"new_base_sha": sha})
}

func (s *reviewSequence) rebased(base, head string) {
	s.t.Helper()
	s.apply(ingest.EventRebaseCompleted, map[string]any{"order_id": deliveryOrderID, "base_sha": base, "head_sha": head})
}

func (s *reviewSequence) conflicted(base string) {
	s.t.Helper()
	s.apply(ingest.EventRebaseConflicted, map[string]any{"order_id": deliveryOrderID, "base_sha": base})
}

// requireRebase checks that the last event planned the effects before, then
// one rebase_order onto base with a lease on the order's recorded head.
func (s *reviewSequence) requireRebase(base string, before ...EffectType) {
	s.t.Helper()
	s.requireRebaseLease(base, s.order().Delivery.HeadSHA, before...)
}

func (s *reviewSequence) requireRebaseLease(base, lease string, before ...EffectType) {
	s.t.Helper()
	assertEffectTypes(s.t, s.effects, append(before, EffectRebaseOrder)...)
	var payload RebaseOrderPayload
	if err := json.Unmarshal(s.effects[len(s.effects)-1].Payload, &payload); err != nil {
		s.t.Fatalf("decode rebase_order: %v", err)
	}
	want := RebaseOrderPayload{OrderID: deliveryOrderID, Branch: "polaris/d1", BaseSHA: base, LeaseSHA: lease}
	if payload != want {
		s.t.Fatalf("rebase_order = %+v, want %+v", payload, want)
	}
}

func (s *reviewSequence) requireSyncPending(want bool) {
	s.t.Helper()
	if got := s.order().Delivery.SyncPending; got != want {
		s.t.Fatalf("SyncPending = %v, want %v", got, want)
	}
}

func (s *reviewSequence) requireSHAs(base, head string) {
	s.t.Helper()
	d := s.order().Delivery
	if d.BaseSHA != base || d.HeadSHA != head {
		s.t.Fatalf("base/head = %s/%s, want %s/%s", d.BaseSHA, d.HeadSHA, base, head)
	}
}

// setOrder edits the sequence's order in place.
func (s *reviewSequence) setOrder(edit func(*state.OrderNode)) {
	order := s.order()
	edit(&order)
	s.state.Orders[deliveryOrderID] = order
}

// running returns stage as a stage with a live attempt.
func running(stage state.StageNode) state.StageNode {
	stage.Status = state.StageRunning
	stage.Attempts = []state.AttemptNode{{AttemptID: "att-run", Status: state.AttemptRunning}}
	return stage
}

func TestMainAdvancedReactsPerOrderState(t *testing.T) {
	stages := func(statuses ...state.StageLifecycleStatus) []state.StageNode {
		out := make([]state.StageNode, 0, len(statuses))
		for i, status := range statuses {
			stage := state.StageNode{StageIndex: i, TaskKey: "s", Status: status}
			if status == state.StageRunning {
				stage = running(stage)
				stage.Attempts[0].AttemptID = "att-" + string(rune('a'+i))
			}
			out = append(out, stage)
		}
		return out
	}
	branch := func(base string) *state.OrderDeliveryNode {
		return &state.OrderDeliveryNode{Branch: "polaris/x", BaseSHA: base, HeadSHA: "head"}
	}

	tests := []struct {
		name       string
		order      state.OrderNode
		wantSync   bool
		wantRebase bool
	}{
		{
			name:       "in review rebases",
			order:      state.OrderNode{Status: state.OrderInReview, Stages: stages(state.StageCompleted), Delivery: branch("old")},
			wantSync:   true,
			wantRebase: true,
		},
		{
			name:     "active with a stage dispatching waits for the stage",
			order:    state.OrderNode{Status: state.OrderActive, Stages: stages(state.StageDispatching, state.StagePending), Delivery: branch("old")},
			wantSync: true,
		},
		{
			name: "already owing a rebase plans nothing more",
			order: state.OrderNode{Status: state.OrderInReview, Stages: stages(state.StageCompleted),
				Delivery: &state.OrderDeliveryNode{Branch: "polaris/x", BaseSHA: "old", HeadSHA: "head", SyncPending: true}},
			wantSync: true,
		},
		{
			name:     "active with a stage running waits for the stage",
			order:    state.OrderNode{Status: state.OrderActive, Stages: stages(state.StageRunning, state.StagePending), Delivery: branch("old")},
			wantSync: true,
		},
		{
			name:       "active between stages rebases before the next dispatch",
			order:      state.OrderNode{Status: state.OrderActive, Stages: stages(state.StageCompleted, state.StagePending), Delivery: branch("old")},
			wantSync:   true,
			wantRebase: true,
		},
		{
			name:       "pending with a branch rebases",
			order:      state.OrderNode{Status: state.OrderPending, Stages: stages(state.StagePending), Delivery: branch("old")},
			wantSync:   true,
			wantRebase: true,
		},
		{
			name:  "landing is left to land",
			order: state.OrderNode{Status: state.OrderLanding, Stages: stages(state.StageCompleted, state.StageRunning), Delivery: branch("old")},
		},
		{
			name:  "queued without a branch starts from the new main",
			order: state.OrderNode{Status: state.OrderPending, Stages: stages(state.StagePending), Delivery: &state.OrderDeliveryNode{Tracker: testTrackerRef}},
		},
		{
			name:  "no delivery",
			order: state.OrderNode{Status: state.OrderActive, Stages: stages(state.StagePending)},
		},
		{
			name:  "already on the new head",
			order: state.OrderNode{Status: state.OrderInReview, Stages: stages(state.StageCompleted), Delivery: branch("new")},
		},
		{
			name:  "failed is terminal",
			order: state.OrderNode{Status: state.OrderFailed, Stages: stages(state.StageFailed), Delivery: branch("old")},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tc.order.OrderID = "o1"
			current := state.State{Orders: map[string]state.OrderNode{"o1": tc.order}, MainHeadSHA: "old"}
			next, effects, err := Reduce(current, mustStateEvent(5, ingest.EventMainAdvanced, map[string]any{"new_base_sha": "new"}, fixtureTime()))
			if err != nil {
				t.Fatalf("reduce: %v", err)
			}
			if err := next.Validate(); err != nil {
				t.Fatalf("validate: %v", err)
			}
			if next.MainHeadSHA != "new" {
				t.Fatalf("MainHeadSHA = %q, want new", next.MainHeadSHA)
			}
			order := next.Orders["o1"]
			if got := order.Delivery != nil && order.Delivery.SyncPending; got != tc.wantSync {
				t.Fatalf("SyncPending = %v, want %v", got, tc.wantSync)
			}
			if tc.wantRebase {
				assertEffectTypes(t, effects, EffectRebaseOrder)
			} else {
				assertEffectTypes(t, effects)
			}
			if order.Status != tc.order.Status || !reflect.DeepEqual(order.Stages, tc.order.Stages) {
				t.Fatalf("main_advanced changed status or stages: %+v", order)
			}

			// The same head again is a no-op.
			again, effects, err := Reduce(next, mustStateEvent(6, ingest.EventMainAdvanced, map[string]any{"new_base_sha": "new"}, fixtureTime()))
			if err != nil || len(effects) != 0 || !reflect.DeepEqual(again, next) {
				t.Fatalf("repeated main_advanced changed state: %v, %d effects", err, len(effects))
			}
		})
	}
}

func TestMainAdvancedIgnoresEmptyHead(t *testing.T) {
	s := newReviewSequence(t)
	s.applyIgnored(ingest.EventMainAdvanced, map[string]any{"new_base_sha": "  "})
}

func TestInReviewCleanRebaseReprovesAndReturnsToReview(t *testing.T) {
	s := newReviewSequence(t)
	reviewAt := s.order().Delivery.ReviewRequestedAt

	s.mainAdvanced("main2")
	s.requireStatus(state.OrderInReview, 0)
	s.requireSyncPending(true)
	s.requireRebase("main2")

	s.rebased("main2", "head-rebased")
	s.requireStatus(state.OrderActive, 0)
	s.requireSyncPending(false)
	s.requireSHAs("main2", "head-rebased")
	s.requireStages("execute:completed", "test-proof:completed", "test-proof:pending")
	if clone := s.order().Stages[2]; clone.Kind != state.StageKindProof || clone.ReviewRound != 0 || len(clone.Attempts) != 0 {
		t.Fatalf("proof clone = %+v, want a fresh round 0 proof stage", clone)
	}
	assertEffectTypes(t, s.effects)

	s.completeRemaining()
	s.requireStatus(state.OrderInReview, 0)
	assertEffectTypes(t, s.effects, EffectPublishPR)
	if got := s.order().Delivery.ReviewRequestedAt; !got.After(reviewAt) {
		t.Fatalf("ReviewRequestedAt = %v, want after the earlier request %v", got, reviewAt)
	}

	// A duplicate result changes nothing.
	s.applyIgnored(ingest.EventRebaseCompleted, map[string]any{"order_id": deliveryOrderID, "base_sha": "main2", "head_sha": "head-rebased"})
}

// TestDriveOrderReprovesAfterARebaseThatStalesItsProof gives a drive order
// in review, whose proof the rebase left out of date, a drive stage in the
// same round that re-runs the verifiers; with proof still current, or none
// stale reported, it stays in review.
func TestDriveOrderReprovesAfterARebaseThatStalesItsProof(t *testing.T) {
	driveOrder := func(s *reviewSequence) {
		s.setOrder(func(o *state.OrderNode) {
			o.Stages = []state.StageNode{{StageIndex: 0, TaskKey: "drive", Skill: "drive", Provider: "claude", Model: "m",
				Runtime: "process", Kind: state.StageKindDrive, Status: state.StageCompleted}}
			o.Delivery.ReviewRound = 1
		})
	}

	s := newReviewSequence(t)
	driveOrder(s)
	s.mainAdvanced("main2")
	before := s.order().Delivery
	s.apply(ingest.EventRebaseCompleted, map[string]any{"order_id": deliveryOrderID, "base_sha": "main2", "head_sha": "head-rebased", "proof_stale": true})
	s.requireStatus(state.OrderActive, 1)
	s.requireStages("drive:completed", "drive:pending")
	reprove := s.order().Stages[1]
	if reprove.Kind != state.StageKindDrive || reprove.ReviewRound != 1 || reprove.Model != "m" ||
		!strings.HasPrefix(reprove.ExtraPrompt, "re-prove after rebase · ") || !strings.Contains(reprove.ExtraPrompt, "main2") {
		t.Fatalf("re-prove stage = %+v, want a drive stage in round 1 telling the driver to re-run the verifiers", reprove)
	}
	// The driver scopes the re-prove to what the rebase brought in, so it
	// is told the base and head the proof was taken on.
	for _, want := range []string{"from base " + before.BaseSHA, "(head " + before.HeadSHA + ")", "re-prove only what the rebase changed"} {
		if !strings.Contains(reprove.ExtraPrompt, want) {
			t.Fatalf("re-prove prompt = %q, want it to contain %q", reprove.ExtraPrompt, want)
		}
	}

	current := newReviewSequence(t)
	driveOrder(current)
	current.mainAdvanced("main2")
	current.rebased("main2", "head-rebased")
	current.requireStatus(state.OrderInReview, 1)
	current.requireStages("drive:completed")
}

// TestSecondRebaseAddsNoSecondReprove leaves one pending re-prove stage
// when main moves twice before it dispatches: a drive stage still to run
// already proves the branch, as does a pending rework drive stage.
func TestSecondRebaseAddsNoSecondReprove(t *testing.T) {
	s := newReviewSequence(t)
	s.setOrder(func(o *state.OrderNode) {
		o.Stages = []state.StageNode{{StageIndex: 0, TaskKey: "drive", Skill: "drive", Kind: state.StageKindDrive, Status: state.StageCompleted}}
	})
	stale := func(base, head string) {
		s.t.Helper()
		s.apply(ingest.EventRebaseCompleted, map[string]any{"order_id": deliveryOrderID, "base_sha": base, "head_sha": head, "proof_stale": true})
	}
	s.mainAdvanced("main2")
	stale("main2", "head-2")
	s.mainAdvanced("main3")
	stale("main3", "head-3")
	s.requireStages("drive:completed", "drive:pending")
	s.requireSHAs("main3", "head-3")

	// A pending rework drive stage proves the branch too.
	rework := newReviewSequence(t)
	rework.setOrder(func(o *state.OrderNode) {
		o.Status = state.OrderActive
		o.Stages = []state.StageNode{
			{StageIndex: 0, TaskKey: "drive", Skill: "drive", Kind: state.StageKindDrive, Status: state.StageCompleted},
			{StageIndex: 1, TaskKey: "drive", Skill: "drive", Kind: state.StageKindDrive, Status: state.StagePending, ReviewRound: 1},
		}
	})
	rework.mainAdvanced("main2")
	rework.apply(ingest.EventRebaseCompleted, map[string]any{"order_id": deliveryOrderID, "base_sha": "main2", "head_sha": "head-2", "proof_stale": true})
	rework.requireStages("drive:completed", "drive:pending")
}

// TestDriveOrderConflictAddsResolveAndReprove follows the resolve a conflict
// adds to a drive order in review with a re-prove drive stage, since a
// drive order has no proof stages to run again on the resolved branch.
func TestDriveOrderConflictAddsResolveAndReprove(t *testing.T) {
	s := newReviewSequence(t)
	s.setOrder(func(o *state.OrderNode) {
		o.Stages = []state.StageNode{{StageIndex: 0, TaskKey: "drive", Skill: "drive", Kind: state.StageKindDrive, Status: state.StageCompleted}}
	})
	s.mainAdvanced("main2")
	s.conflicted("main2")
	s.requireStatus(state.OrderActive, 0)
	s.requireStages("drive:completed", "resolve:pending", "drive:pending")
	if reprove := s.order().Stages[2]; reprove.Kind != state.StageKindDrive || !strings.HasPrefix(reprove.ExtraPrompt, "re-prove after rebase · ") {
		t.Fatalf("stage after resolve = %+v, want a re-prove drive stage", reprove)
	}
}

func TestInReviewNoopRebaseStaysInReview(t *testing.T) {
	s := newReviewSequence(t)
	s.mainAdvanced("main2")
	// main moved without touching the branch's history: the rebase left
	// the head where it was, so the proof is still current.
	s.rebased("main2", "head")
	s.requireStatus(state.OrderInReview, 0)
	s.requireSyncPending(false)
	s.requireSHAs("main2", "head")
	s.requireStages("execute:completed", "test-proof:completed")
	assertEffectTypes(t, s.effects)
}

func TestInReviewWithoutProofStaysInReviewAfterRebase(t *testing.T) {
	s := newReviewSequence(t)
	s.setOrder(func(o *state.OrderNode) { o.Stages = o.Stages[:1] })
	s.mainAdvanced("main2")
	s.rebased("main2", "head-rebased")
	s.requireStatus(state.OrderInReview, 0)
	s.requireStages("execute:completed")
	s.requireSHAs("main2", "head-rebased")
}

func TestInReviewConflictAddsResolveAndProof(t *testing.T) {
	s := newReviewSequence(t)
	s.mainAdvanced("main2")
	s.conflicted("main2")
	s.requireStatus(state.OrderActive, 0)
	s.requireSyncPending(false)
	s.requireSHAs("base", "head")
	s.requireStages("execute:completed", "test-proof:completed", "resolve:pending", "test-proof:pending")
	if resolve := s.order().Stages[2]; resolve.Kind != state.StageKindResolve {
		t.Fatalf("resolve stage = %+v", resolve)
	}

	s.completeRemaining()
	s.requireStatus(state.OrderInReview, 0)
	assertEffectTypes(t, s.effects, EffectPublishPR)

	// A late duplicate conflict report changes nothing.
	s.applyIgnored(ingest.EventRebaseConflicted, map[string]any{"order_id": deliveryOrderID, "base_sha": "main2"})
}

func TestRunningStageRebasesWhenItCompletes(t *testing.T) {
	s := newReviewSequence(t)
	s.setOrder(func(o *state.OrderNode) {
		o.Status = state.OrderActive
		o.Stages[0] = running(o.Stages[0])
		o.Stages[1].Status = state.StagePending
		o.Delivery.HeadSHA = "base"
	})

	s.mainAdvanced("main2")
	s.requireSyncPending(true)
	assertEffectTypes(t, s.effects)

	// The stage's completion pushes its commit, so the remote is at the
	// lease, then plans the rebase.
	s.apply(ingest.EventStageCompleted, map[string]any{"order_id": deliveryOrderID, "stage_index": 0, "head_sha": "head-execute"})
	s.requireStatus(state.OrderActive, 0)
	s.requireRebase("main2", EffectPushBranch)
	s.requireSHAs("base", "head-execute")

	s.rebased("main2", "head-execute-rebased")
	s.requireSyncPending(false)
	s.requireSHAs("main2", "head-execute-rebased")
	// Proof has not run yet, so nothing is cloned: it runs next, on the
	// rebased branch.
	s.requireStages("execute:completed", "test-proof:pending")
	assertEffectTypes(t, s.effects)
}

func TestLastStageWaitsForRebaseBeforeReview(t *testing.T) {
	s := newReviewSequence(t)
	s.setOrder(func(o *state.OrderNode) {
		o.Status = state.OrderActive
		o.Stages[1] = running(o.Stages[1])
	})

	s.mainAdvanced("main2")
	s.apply(ingest.EventStageCompleted, map[string]any{"order_id": deliveryOrderID, "stage_index": 1, "head_sha": "head-proof"})
	// Every stage is done, but review waits for the rebase.
	s.requireStatus(state.OrderActive, 0)
	s.requireRebase("main2", EffectPushBranch)

	s.rebased("main2", "head-proof-rebased")
	// The proof just made is out of date on the rebased branch.
	s.requireStatus(state.OrderActive, 0)
	s.requireStages("execute:completed", "test-proof:completed", "test-proof:pending")

	s.completeRemaining()
	s.requireStatus(state.OrderInReview, 0)
	assertEffectTypes(t, s.effects, EffectPublishPR)
}

func TestHeldPipelineWithoutProofGoesToReviewAfterRebase(t *testing.T) {
	s := newReviewSequence(t)
	s.setOrder(func(o *state.OrderNode) {
		o.Status = state.OrderActive
		o.Stages = []state.StageNode{running(o.Stages[0])}
	})
	s.mainAdvanced("main2")
	s.apply(ingest.EventStageCompleted, map[string]any{"order_id": deliveryOrderID, "stage_index": 0, "head_sha": "head-execute"})
	s.requireRebase("main2", EffectPushBranch)

	s.rebased("main2", "head-execute-rebased")
	s.requireStatus(state.OrderInReview, 0)
	assertEffectTypes(t, s.effects, EffectPublishPR)
}

func TestRebaseCatchesUpWithMainThatMovedAgain(t *testing.T) {
	s := newReviewSequence(t)
	s.mainAdvanced("main2")
	s.requireRebase("main2")

	// main moves again while the first rebase is queued: its result
	// catches up, so nothing new is planned now.
	s.mainAdvanced("main3")
	assertEffectTypes(t, s.effects)
	if s.state.MainHeadSHA != "main3" {
		t.Fatalf("MainHeadSHA = %q, want main3", s.state.MainHeadSHA)
	}

	s.rebased("main2", "head-on-main2")
	s.requireStatus(state.OrderInReview, 0)
	s.requireSyncPending(true)
	s.requireSHAs("base", "head")
	// The lease is the head the first rebase pushed.
	s.requireRebaseLease("main3", "head-on-main2")

	s.rebased("main3", "head-on-main3")
	s.requireStatus(state.OrderActive, 0)
	s.requireSyncPending(false)
	s.requireSHAs("main3", "head-on-main3")
	s.requireStages("execute:completed", "test-proof:completed", "test-proof:pending")
}

func TestRebaseResultsIgnoredWithoutSyncPending(t *testing.T) {
	s := newReviewSequence(t)
	s.applyIgnored(ingest.EventRebaseCompleted, map[string]any{"order_id": deliveryOrderID, "base_sha": "main2", "head_sha": "x"})
	s.applyIgnored(ingest.EventRebaseConflicted, map[string]any{"order_id": deliveryOrderID, "base_sha": "main2"})
	s.applyIgnored(ingest.EventRebaseCompleted, map[string]any{"order_id": "missing", "base_sha": "main2", "head_sha": "x"})

	s.mainAdvanced("main2")
	s.applyIgnored(ingest.EventRebaseCompleted, map[string]any{"order_id": deliveryOrderID, "base_sha": "", "head_sha": "x"})
}

func TestApprovedWhileRebaseQueuedLandsAfterIt(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		s := newReviewSequence(t)
		s.mainAdvanced("main2")
		s.approve(0)
		s.requireStatus(state.OrderLanding, 0)
		s.requireSyncPending(true)

		if conflict {
			s.conflicted("main2")
		} else {
			s.rebased("main2", "head-rebased")
		}
		// land rebases and re-checks itself: no resolve, no proof clones.
		s.requireStatus(state.OrderLanding, 0)
		s.requireSyncPending(false)
		s.requireStages("execute:completed", "test-proof:completed", "land:pending")
		assertEffectTypes(t, s.effects)
	}
}

func TestRebaseFailedForGoodReleasesOrder(t *testing.T) {
	s := newReviewSequence(t)
	s.setOrder(func(o *state.OrderNode) {
		o.Status = state.OrderActive
		o.Stages = []state.StageNode{running(o.Stages[0])}
	})
	s.mainAdvanced("main2")
	s.apply(ingest.EventStageCompleted, map[string]any{"order_id": deliveryOrderID, "stage_index": 0, "head_sha": "head-execute"})
	s.requireRebase("main2", EffectPushBranch)
	effectID := s.effects[len(s.effects)-1].EffectID

	failed := func(retryAt time.Time) map[string]any {
		return map[string]any{
			"effect_id": effectID, "order_id": deliveryOrderID, "type": string(EffectRebaseOrder),
			"error": "fetch failed", "retry_at": retryAt,
		}
	}
	// A failure that will be retried keeps the order held.
	s.apply(ingest.EventEffectFailed, failed(s.at().Add(time.Minute)))
	s.requireSyncPending(true)
	s.requireStatus(state.OrderActive, 0)
	assertEffectTypes(t, s.effects)

	// For good: the order is released and its finished pipeline settles.
	s.apply(ingest.EventEffectFailed, failed(time.Time{}))
	s.requireSyncPending(false)
	s.requireStatus(state.OrderInReview, 0)
	assertEffectTypes(t, s.effects, EffectPublishPR)
}

func TestStageResetWhileRebaseOwedStartsIt(t *testing.T) {
	s := newReviewSequence(t)
	s.setOrder(func(o *state.OrderNode) {
		o.Status = state.OrderActive
		o.Stages[1] = running(o.Stages[1])
	})
	s.mainAdvanced("main2")
	assertEffectTypes(t, s.effects)

	s.apply(ingest.EventStageReset, map[string]any{"order_id": deliveryOrderID, "stage_index": 1, "reason": "restart"})
	s.requireRebase("main2")
	s.requireSyncPending(true)
}

func TestFailedStageClearsSyncPending(t *testing.T) {
	s := newReviewSequence(t)
	s.setOrder(func(o *state.OrderNode) {
		o.Status = state.OrderActive
		o.Stages[1] = running(o.Stages[1])
	})
	s.mainAdvanced("main2")
	s.apply(ingest.EventStageFailed, map[string]any{"order_id": deliveryOrderID, "stage_index": 1, "error": "boom"})
	s.requireStatus(state.OrderFailed, 0)
	s.requireSyncPending(false)
}

func TestSynthesizeReproveClonesProofInCurrentRound(t *testing.T) {
	order := state.OrderNode{
		Stages: []state.StageNode{
			{StageIndex: 0, TaskKey: "execute", Status: state.StageCompleted},
			{StageIndex: 1, TaskKey: "test-proof", Kind: state.StageKindProof, Status: state.StageCompleted,
				Attempts: []state.AttemptNode{{AttemptID: "a1", Status: state.AttemptCompleted}}},
			{StageIndex: 2, TaskKey: "drive", Kind: state.StageKindDrive, Status: state.StageCompleted, ReviewRound: 1},
			{StageIndex: 3, TaskKey: "test-proof", Kind: state.StageKindProof, Status: state.StageCompleted, ReviewRound: 1},
		},
		Delivery: &state.OrderDeliveryNode{ReviewRound: 1},
	}
	got := SynthesizeReprove(order)
	if len(got) != 5 {
		t.Fatalf("stages = %d, want 5", len(got))
	}
	clone := got[4]
	if clone.StageIndex != 4 || clone.TaskKey != "test-proof" || clone.Status != state.StagePending ||
		clone.ReviewRound != 1 || len(clone.Attempts) != 0 {
		t.Fatalf("clone = %+v", clone)
	}
	if len(order.Stages) != 4 {
		t.Fatal("SynthesizeReprove changed the order's own stages")
	}
}

func TestHasStaleProof(t *testing.T) {
	proof := func(status state.StageLifecycleStatus) state.StageNode {
		return state.StageNode{Kind: state.StageKindProof, Status: status}
	}
	tests := []struct {
		name   string
		stages []state.StageNode
		want   bool
	}{
		{"no proof", []state.StageNode{{Status: state.StageCompleted}}, false},
		{"proof done", []state.StageNode{proof(state.StageCompleted)}, true},
		{"proof still to run", []state.StageNode{proof(state.StageCompleted), proof(state.StagePending)}, false},
		{"proof skipped only", []state.StageNode{proof(state.StageSkipped)}, false},
	}
	for _, tc := range tests {
		if got := hasStaleProof(state.OrderNode{Stages: tc.stages}); got != tc.want {
			t.Errorf("%s: hasStaleProof = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// countProof returns how many proof stages the order has.
func (s *reviewSequence) countProof() int {
	n := 0
	for _, stage := range s.order().Stages {
		if stage.Kind == state.StageKindProof {
			n++
		}
	}
	return n
}

// TestRepeatedMovesAddOneProofStagePerTask re-proves three times and
// resolves twice in round 0: each event adds one proof stage per proof task,
// never a copy of every earlier clone.
func TestRepeatedMovesAddOneProofStagePerTask(t *testing.T) {
	s := newReviewSequence(t)
	s.setOrder(func(o *state.OrderNode) {
		o.Stages = append(o.Stages, state.StageNode{
			StageIndex: 2, TaskKey: "verify-ios", Skill: "verify-ios", Kind: state.StageKindProof, Status: state.StageCompleted,
		})
	})
	const tasks = 2
	for i, conflict := range []bool{false, true, false, true, false} {
		before := s.countProof()
		main := "main" + string(rune('a'+i))
		s.mainAdvanced(main)
		if conflict {
			s.conflicted(main)
		} else {
			s.rebased(main, "head-"+main)
		}
		if added := s.countProof() - before; added != tasks {
			t.Fatalf("event %d added %d proof stages, want %d", i, added, tasks)
		}
		s.completeRemaining()
		s.requireStatus(state.OrderInReview, 0)
	}
}

func TestMainAdvancedReplansLostRebase(t *testing.T) {
	s := newReviewSequence(t)
	s.mainAdvanced("main2")
	s.requireRebase("main2")

	// The same head with nothing to re-plan changes nothing.
	s.applyIgnored(ingest.EventMainAdvanced, map[string]any{"new_base_sha": "main2"})
	// Re-planning an order that owes no rebase changes nothing either.
	s.applyIgnored(ingest.EventMainAdvanced, map[string]any{"new_base_sha": "main2", "replan_order_ids": []string{"missing"}})

	// The loop found no rebase_order in the ledger: plan it again.
	s.apply(ingest.EventMainAdvanced, map[string]any{"new_base_sha": "main2", "replan_order_ids": []string{deliveryOrderID}})
	s.requireRebase("main2")
	s.requireSyncPending(true)

	// With main moving at the same time, the re-plan targets the new head.
	s.apply(ingest.EventMainAdvanced, map[string]any{"new_base_sha": "main3", "replan_order_ids": []string{deliveryOrderID}})
	s.requireRebase("main3")
}

func TestReplanSkipsOrderWithRunningStage(t *testing.T) {
	s := newReviewSequence(t)
	s.setOrder(func(o *state.OrderNode) {
		o.Status = state.OrderActive
		o.Stages[1] = running(o.Stages[1])
	})
	s.mainAdvanced("main2")
	s.applyIgnored(ingest.EventMainAdvanced, map[string]any{"new_base_sha": "main2", "replan_order_ids": []string{deliveryOrderID}})
}

func TestTerminalAndRequeuedOrdersReleaseSyncPending(t *testing.T) {
	owing := func(t *testing.T) *reviewSequence {
		s := newReviewSequence(t)
		s.setOrder(func(o *state.OrderNode) {
			o.Status = state.OrderActive
			o.Stages[1] = running(o.Stages[1])
		})
		s.mainAdvanced("main2")
		s.requireSyncPending(true)
		return s
	}
	t.Run("order_failed", func(t *testing.T) {
		s := owing(t)
		s.apply(ingest.EventOrderFailed, map[string]any{"order_id": deliveryOrderID})
		s.requireSyncPending(false)
	})
	t.Run("order_cancelled", func(t *testing.T) {
		s := owing(t)
		s.apply(ingest.EventOrderCancelled, map[string]any{"order_id": deliveryOrderID})
		s.requireStatus(state.OrderCancelled, 0)
		s.requireSyncPending(false)
	})
	t.Run("pr_closed", func(t *testing.T) {
		s := owing(t)
		s.apply(ingest.EventPRClosed, map[string]any{"order_id": deliveryOrderID, "pr_number": 7})
		s.requireSyncPending(false)
	})
	t.Run("requeue", func(t *testing.T) {
		s := owing(t)
		// Force the flag back on a failed order, as state written before
		// failures released it would have.
		s.apply(ingest.EventStageFailed, map[string]any{"order_id": deliveryOrderID, "stage_index": 1, "error": "boom"})
		s.setOrder(func(o *state.OrderNode) { o.Delivery.SyncPending = true })
		s.apply(ingest.EventOrderRequeued, map[string]any{"order_id": deliveryOrderID})
		s.requireStatus(state.OrderPending, 0)
		s.requireSyncPending(false)
	})
}

func TestConflictOnActiveOrderInsertsResolveNext(t *testing.T) {
	s := newReviewSequence(t)
	s.setOrder(func(o *state.OrderNode) {
		o.Status = state.OrderActive
		o.Stages[1].Status = state.StagePending
		o.Stages[1].Attempts = []state.AttemptNode{{AttemptID: "d1-1-attempt-0", Status: state.AttemptFailed}}
		o.Stages = append(o.Stages, state.StageNode{StageIndex: 2, TaskKey: "docs", Skill: "docs", Status: state.StagePending})
	})
	s.mainAdvanced("main2")
	s.conflicted("main2")
	s.requireStatus(state.OrderActive, 0)
	// resolve runs next; the pending proof already follows it, so no clone.
	s.requireStages("execute:completed", "resolve:pending", "test-proof:pending", "docs:pending")
	for i, stage := range s.order().Stages {
		if stage.StageIndex != i {
			t.Fatalf("stage %d has index %d", i, stage.StageIndex)
		}
	}
	// The shifted stage keeps its failed attempt, renamed to its new index,
	// so resolve's first attempt at index 1 can't collide with it.
	attempts := s.order().Stages[2].Attempts
	if len(attempts) != 1 || attempts[0].AttemptID != "d1-2-attempt-0" || attempts[0].Status != state.AttemptFailed {
		t.Fatalf("shifted stage attempts = %+v, want its failed attempt renamed to d1-2-attempt-0", attempts)
	}
	// Dispatching resolve as the loop would, with attempt d1-1-attempt-0,
	// still validates.
	s.apply(ingest.EventDispatchCompleted, map[string]any{"order_id": deliveryOrderID, "stage_index": 1, "attempt_id": "d1-1-attempt-0"})
}

func TestRenumberAttemptsKeepsForeignIDs(t *testing.T) {
	stage := state.StageNode{Attempts: []state.AttemptNode{
		{AttemptID: "d1-3-attempt-0"}, {AttemptID: "d1-3-attempt-1"}, {AttemptID: "d1-33-attempt-0"}, {AttemptID: "adopted-x"},
	}}
	renumberAttempts(&stage, "d1", 3, 4)
	var got []string
	for _, a := range stage.Attempts {
		got = append(got, a.AttemptID)
	}
	if want := []string{"d1-4-attempt-0", "d1-4-attempt-1", "d1-33-attempt-0", "adopted-x"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("attempt IDs = %v, want %v", got, want)
	}
}

// TestRebaseBeforeFirstCommitContinues: an order whose first stage made no
// commit (head == base since order_branch_created) is rebased between
// stages and comes back with head == base again. That is not work landed
// upstream: the order just moves to the new base and carries on.
func TestRebaseBeforeFirstCommitContinues(t *testing.T) {
	s := newReviewSequence(t)
	s.setOrder(func(o *state.OrderNode) {
		o.Status = state.OrderActive
		o.Stages[1].Status = state.StagePending
		o.Delivery.HeadSHA = o.Delivery.BaseSHA
	})
	s.mainAdvanced("main2")
	s.requireRebase("main2")
	s.rebased("main2", "main2")
	s.requireStatus(state.OrderActive, 0)
	s.requireSyncPending(false)
	s.requireSHAs("main2", "main2")
	s.requireStages("execute:completed", "test-proof:pending")
	for _, effect := range s.effects {
		switch effect.Type {
		case EffectGitHubClosePR, EffectDeleteBranch, EffectGitHubPRComment:
			t.Fatalf("order with no commits yet planned %s", effect.Type)
		}
	}

	// It carries on: its next stage commits and goes to review.
	s.completeRemaining()
	s.requireStatus(state.OrderInReview, 0)
}

func TestConflictWhileStageBusyIsIgnored(t *testing.T) {
	s := newReviewSequence(t)
	s.mainAdvanced("main2")
	// Defensive: dispatch holds the order, but a stage got running anyway.
	s.setOrder(func(o *state.OrderNode) {
		o.Status = state.OrderActive
		o.Stages[1] = running(o.Stages[1])
	})
	s.applyIgnored(ingest.EventRebaseConflicted, map[string]any{"order_id": deliveryOrderID, "base_sha": "main2"})
	s.requireSyncPending(true)

	// The stage's completion plans the rebase again.
	s.apply(ingest.EventStageCompleted, map[string]any{"order_id": deliveryOrderID, "stage_index": 1, "head_sha": "head-proof"})
	s.requireRebase("main2", EffectPushBranch)
}

func TestZeroCommitRebaseClosesLandedOrder(t *testing.T) {
	s := newReviewSequence(t)
	s.track()
	s.mainAdvanced("main2")
	// The rebase dropped every commit: the work is already on main.
	s.rebased("main2", "main2")
	s.requireStatus(state.OrderCompleted, 0)
	s.requireSyncPending(false)
	s.requireStages("execute:completed", "test-proof:completed")
	assertEffectTypes(t, s.effects, EffectGitHubPRComment, EffectGitHubClosePR, EffectDeleteBranch, EffectTrackerTransition)
	var comment GitHubPRCommentPayload
	if err := json.Unmarshal(s.effects[0].Payload, &comment); err != nil || comment.PRNumber != 7 ||
		comment.Body != "Polaris: the changes on this branch are already on the base branch (main2); closing." {
		t.Fatalf("comment = %+v, %v", comment, err)
	}
	var transition TrackerTransitionPayload
	if err := json.Unmarshal(s.effects[3].Payload, &transition); err != nil || transition.To != "done" {
		t.Fatalf("transition = %+v, %v", transition, err)
	}
}

func TestZeroCommitRebaseWithoutPRSkipsGitHub(t *testing.T) {
	s := newReviewSequence(t)
	s.setOrder(func(o *state.OrderNode) {
		o.Status = state.OrderActive
		o.Stages[1].Status = state.StagePending
		o.Delivery.PRNumber = 0
	})
	s.mainAdvanced("main2")
	s.rebased("main2", "main2")
	s.requireStatus(state.OrderCompleted, 0)
	s.requireStages("execute:completed", "test-proof:skipped")
	assertEffectTypes(t, s.effects, EffectDeleteBranch)
}

func TestLeavingReviewMovesIssueToInProgress(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		s := newReviewSequence(t)
		s.track()
		s.mainAdvanced("main2")
		if conflict {
			s.conflicted("main2")
		} else {
			s.rebased("main2", "head-rebased")
		}
		s.requireStatus(state.OrderActive, 0)
		assertEffectTypes(t, s.effects, EffectTrackerWorkpad, EffectTrackerTransition)
		var transition TrackerTransitionPayload
		if err := json.Unmarshal(s.effects[1].Payload, &transition); err != nil || transition.To != "in_progress" {
			t.Fatalf("conflict=%v: transition = %+v, %v", conflict, transition, err)
		}
	}
}
