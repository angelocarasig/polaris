package reducer

import (
	"testing"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/state"
)

// held returns s with the delivery order's PR held.
func held(s state.State) state.State {
	order := s.Orders[deliveryOrderID]
	delivery := *order.Delivery
	delivery.HoldPR = true
	order.Delivery = &delivery
	s.Orders[deliveryOrderID] = order
	return s
}

// twoStages returns an active delivery order whose first stage is running
// and second is pending, so completing the first leaves the pipeline open.
func twoStages(prNumber int) state.State {
	s := tracked(deliveryState(state.OrderActive, prNumber))
	order := s.Orders[deliveryOrderID]
	order.Stages = append(order.Stages, stageNode(1, "execute", "", state.StagePending))
	s.Orders[deliveryOrderID] = order
	return s
}

func prHoldEvent(id ingest.EventID, hold bool) ingest.StateEvent {
	return mustStateEvent(id, ingest.EventPRHoldSet, map[string]any{
		"order_id": deliveryOrderID, "hold": hold,
	}, fixtureTime())
}

func TestHeldOrderStaysOffGitHub(t *testing.T) {
	// A stage commit mid-pipeline opens no draft PR.
	next, effects, err := Reduce(held(twoStages(0)), stageCompletedEvent(0, "new-head"))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	if hasEffect(effects, EffectOpenDraftPR) || hasEffect(effects, EffectPushBranch) {
		t.Fatalf("held stage commit planned %v, want nothing on GitHub", effectTypes(effects))
	}

	// Finishing the pipeline enters review without publishing or moving
	// the issue.
	done, effects, err := Reduce(held(tracked(deliveryState(state.OrderActive, 0))), stageCompletedEvent(0, "new-head"))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	if got := done.Orders[deliveryOrderID].Status; got != state.OrderInReview {
		t.Fatalf("status = %q, want in_review", got)
	}
	assertEffectTypes(t, effects, EffectTrackerWorkpad)

	// A rebase stays local.
	batch := newEffectBatch(stageCompletedEvent(0, "x"))
	if err := batch.rebaseOrder(next.Orders[deliveryOrderID], "main"); err != nil {
		t.Fatalf("rebase: %v", err)
	}
	if got := decodePayload[RebaseOrderPayload](t, batch.effects[0]); !got.Local {
		t.Fatalf("rebase payload = %+v, want local", got)
	}
}

func TestHeldOrderCannotBeApproved(t *testing.T) {
	start := held(inReviewRound(1))
	order := start.Orders[deliveryOrderID]
	order.Delivery.PRNumber = 0
	start.Orders[deliveryOrderID] = order

	approve := mustStateEvent(30, ingest.EventReviewActionRequested, map[string]any{
		"order_id": deliveryOrderID, "action": state.ReviewActionApprove, "round": 1,
	}, fixtureTime())
	if _, effects, err := Reduce(start, approve); err != nil || len(effects) != 0 {
		t.Fatalf("approve held: effects %v, err %v", effectTypes(effects), err)
	}

	external := mustStateEvent(31, ingest.EventReviewApprovedExternal, map[string]any{
		"order_id": deliveryOrderID, "review_round": 1, "head_sha": "head",
	}, fixtureTime())
	next, _, err := Reduce(start, external)
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	if got := next.Orders[deliveryOrderID].Status; got != state.OrderInReview {
		t.Fatalf("status = %q, want in_review: a held order does not land", got)
	}
}

func TestReleasingHoldRaisesPR(t *testing.T) {
	// In review: publish, which opens and readies the PR.
	review := held(inReviewRound(1))
	order := review.Orders[deliveryOrderID]
	order.Delivery.PRNumber = 0
	review.Orders[deliveryOrderID] = order
	next, effects, err := Reduce(review, prHoldEvent(40, false))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	if next.Orders[deliveryOrderID].Delivery.HoldPR {
		t.Fatal("hold still on")
	}
	assertEffectTypes(t, effects, EffectPublishPR)

	// Mid-pipeline with commits: open the draft PR.
	active := held(twoStages(0))
	order = active.Orders[deliveryOrderID]
	order.Delivery.HeadSHA = "moved"
	active.Orders[deliveryOrderID] = order
	if _, effects, err := Reduce(active, prHoldEvent(41, false)); err != nil || !hasEffect(effects, EffectOpenDraftPR) {
		t.Fatalf("release mid-pipeline: effects %v, err %v", effectTypes(effects), err)
	}

	// Mid-pipeline before any commit: nothing to show yet.
	fresh := held(twoStages(0))
	order = fresh.Orders[deliveryOrderID]
	order.Delivery.HeadSHA = order.Delivery.BaseSHA
	fresh.Orders[deliveryOrderID] = order
	if _, effects, err := Reduce(fresh, prHoldEvent(42, false)); err != nil || len(effects) != 0 {
		t.Fatalf("release before commits: effects %v, err %v", effectTypes(effects), err)
	}
}

func TestHoldAppliesOnlyBeforePublish(t *testing.T) {
	// A published PR can't be held.
	published := inReviewRound(1)
	next, _, err := Reduce(published, prHoldEvent(50, true))
	if err != nil || next.Orders[deliveryOrderID].Delivery.HoldPR {
		t.Fatalf("hold on published PR: hold %v, err %v", next.Orders[deliveryOrderID].Delivery.HoldPR, err)
	}

	// A draft PR can.
	draft := twoStages(7)
	order := draft.Orders[deliveryOrderID]
	order.Delivery.PRDraft = true
	draft.Orders[deliveryOrderID] = order
	next, effects, err := Reduce(draft, prHoldEvent(51, true))
	if err != nil || !next.Orders[deliveryOrderID].Delivery.HoldPR || len(effects) != 0 {
		t.Fatalf("hold on draft: hold %v, effects %v, err %v", next.Orders[deliveryOrderID].Delivery.HoldPR, effectTypes(effects), err)
	}

	// Setting the same value again changes nothing.
	again, effects, err := Reduce(next, prHoldEvent(52, true))
	if err != nil || len(effects) != 0 || again.LastEventID != next.LastEventID {
		t.Fatalf("repeat hold: effects %v, err %v", effectTypes(effects), err)
	}
}

func TestOrderCreatedCarriesHold(t *testing.T) {
	event := mustStateEvent(60, ingest.EventOrderCreated, map[string]any{
		"order_id":    "ALE-1",
		"title":       "t",
		"stages":      []map[string]any{stageDef("execute", "")},
		"tracker_ref": map[string]any{"provider": "linear", "id": "i", "key": "ALE-1"},
		"hold_pr":     true,
	}, fixtureTime())
	next, _, err := Reduce(state.State{}, event)
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	if d := next.Orders["ALE-1"].Delivery; d == nil || !d.HoldPR {
		t.Fatalf("delivery = %+v, want hold_pr", d)
	}
}
