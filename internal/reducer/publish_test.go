package reducer

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/proof"
)

// midPipelineState is an active delivery order whose first stage is running
// and whose second is still pending, so completing stage 0 does not finish
// the pipeline.
func midPipelineState(prNumber int) state.State {
	s := tracked(deliveryState(state.OrderActive, prNumber))
	order := s.Orders[deliveryOrderID]
	order.Title = "Show login errors"
	order.Stages = append(order.Stages, stageNode(1, "test-proof", "", state.StagePending))
	s.Orders[deliveryOrderID] = order
	return s
}

func decodePayload[T any](t *testing.T, effect Effect) T {
	t.Helper()
	var payload T
	if err := json.Unmarshal(effect.Payload, &payload); err != nil {
		t.Fatalf("decode %s payload: %v", effect.Type, err)
	}
	return payload
}

func TestStageCommitOpensDraftPRThenPushes(t *testing.T) {
	tests := []struct {
		name     string
		prNumber int
		headSHA  string
		want     []EffectType
	}{
		{name: "first commit opens the draft PR", headSHA: "new-head", want: []EffectType{EffectTrackerWorkpad, EffectOpenDraftPR}},
		{name: "later commit is pushed to the PR", prNumber: 7, headSHA: "new-head", want: []EffectType{EffectTrackerWorkpad, EffectPushBranch}},
		{name: "no new commit pushes nothing", prNumber: 7, headSHA: "head", want: []EffectType{EffectTrackerWorkpad}},
		{name: "no head reported pushes nothing", want: []EffectType{EffectTrackerWorkpad}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			next, effects, err := Reduce(midPipelineState(tt.prNumber), stageCompletedEvent(0, tt.headSHA))
			if err != nil {
				t.Fatalf("reduce: %v", err)
			}
			if err := next.Validate(); err != nil {
				t.Fatalf("validate: %v", err)
			}
			if status := next.Orders[deliveryOrderID].Status; status != state.OrderActive {
				t.Fatalf("status = %q, want active", status)
			}
			assertEffectTypes(t, effects, tt.want...)
		})
	}
}

func TestOpenDraftPRPayload(t *testing.T) {
	_, effects, err := Reduce(midPipelineState(0), stageCompletedEvent(0, "new-head"))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	payload := decodePayload[OpenDraftPRPayload](t, effects[1])
	if payload.OrderID != deliveryOrderID || payload.Branch != "polaris/d1" || payload.Title != "Show login errors" || payload.TrackerKey != "ENG-1" {
		t.Fatalf("payload = %+v", payload)
	}
	if len(payload.Workpad.Stages) != 2 || payload.Workpad.Stages[0].Status != string(state.StageCompleted) {
		t.Fatalf("workpad = %+v, want both stages with stage 0 completed", payload.Workpad)
	}
}

func TestPublishPRPayloadCarriesBodyInputs(t *testing.T) {
	start := tracked(deliveryState(state.OrderActive, 7))
	order := start.Orders[deliveryOrderID]
	order.Title = "Show login errors"
	order.Rationale = "Errors were swallowed."
	order.Plan = []string{"Show the error", "Add a test"}
	order.Delivery.ReviewRound = 2
	retry := fixtureTime().Add(-time.Hour)
	order.Stages[0].Attempts = append(order.Stages[0].Attempts, state.AttemptNode{AttemptID: "retry", Status: state.AttemptRunning, StartedAt: retry})
	start.Orders[deliveryOrderID] = order

	_, effects, err := Reduce(start, stageCompletedEvent(0, "new-head"))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	assertEffectTypes(t, effects, EffectTrackerWorkpad, EffectPublishPR)
	got := decodePayload[PublishPRPayload](t, effects[1])
	want := PublishPRPayload{
		OrderID:     deliveryOrderID,
		Branch:      "polaris/d1",
		Title:       "Show login errors",
		Rationale:   "Errors were swallowed.",
		Plan:        []string{"Show the error", "Add a test"},
		TrackerKey:  "ENG-1",
		TrackerURL:  "https://linear.app/x/issue/ENG-1",
		ReviewRound: 2,
		StageStarts: proof.StageStarts{"execute": retry},
		BaseSHA:     "base",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("publish payload = %+v, want %+v", got, want)
	}
}

func prPublished(payload map[string]any) ingest.StateEvent {
	return mustStateEvent(12, ingest.EventPRPublished, payload, fixtureTime())
}

func TestPRPublishedRecordsLinksAndMovesIssue(t *testing.T) {
	start := tracked(deliveryState(state.OrderInReview, 7))
	order := start.Orders[deliveryOrderID]
	order.Delivery.PRDraft = true
	order.Delivery.LastPublishError = "gh: upload failed"
	start.Orders[deliveryOrderID] = order
	links := []map[string]string{
		{"title": "Login demo", "url": "https://github.com/user-attachments/assets/1"},
		{"title": "dropped", "url": " "},
	}

	next, effects, err := Reduce(start, prPublished(map[string]any{
		"order_id": deliveryOrderID, "pr_number": 7, "proof_links": links,
	}))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	if err := next.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	d := next.Orders[deliveryOrderID].Delivery
	wantLinks := []state.ProofLink{{Title: "Login demo", URL: "https://github.com/user-attachments/assets/1"}}
	if d.PRDraft || d.LastPublishError != "" || !reflect.DeepEqual(d.ProofLinks, wantLinks) {
		t.Fatalf("delivery = %+v, want ready, error cleared, links %v", *d, wantLinks)
	}
	assertEffectTypes(t, effects, EffectTrackerWorkpad, EffectTrackerTransition)
	if pad := decodePayload[TrackerWorkpadPayload](t, effects[0]); len(pad.Workpad.ProofLinks) != 1 {
		t.Fatalf("workpad proof links = %+v", pad.Workpad.ProofLinks)
	}
	if tr := decodePayload[TrackerTransitionPayload](t, effects[1]); tr.To != "in_review" {
		t.Fatalf("transition = %+v", tr)
	}

	// The same links again only re-sends the (idempotent) transition.
	_, effects, err = Reduce(next, prPublished(map[string]any{"order_id": deliveryOrderID, "pr_number": 7, "proof_links": links}))
	if err != nil {
		t.Fatalf("reduce again: %v", err)
	}
	assertEffectTypes(t, effects, EffectTrackerTransition)

	// A body that could not be read back keeps the links.
	kept, _, err := Reduce(next, prPublished(map[string]any{"order_id": deliveryOrderID, "pr_number": 7}))
	if err != nil || !reflect.DeepEqual(kept.Orders[deliveryOrderID].Delivery.ProofLinks, wantLinks) {
		t.Fatalf("links without proof_links = %+v (err %v)", kept.Orders[deliveryOrderID].Delivery.ProofLinks, err)
	}

	// The cloned state does not share the links slice.
	kept.Orders[deliveryOrderID].Delivery.ProofLinks[0].Title = "changed"
	if next.Orders[deliveryOrderID].Delivery.ProofLinks[0].Title != "Login demo" {
		t.Fatal("proof links are shared between states")
	}
}

func TestPRPublishedRecordsPRThatPublishOpened(t *testing.T) {
	next, effects, err := Reduce(tracked(deliveryState(state.OrderInReview, 0)), prPublished(map[string]any{
		"order_id": deliveryOrderID, "pr_number": 7, "pr_url": "https://github.com/o/r/pull/7",
		"proof_links": []map[string]string{{"title": "Shot", "url": "https://github.com/user-attachments/assets/2"}},
	}))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	d := next.Orders[deliveryOrderID].Delivery
	if d.PRNumber != 7 || d.PRURL != "https://github.com/o/r/pull/7" || d.PRDraft || len(d.ProofLinks) != 1 {
		t.Fatalf("delivery = %+v", *d)
	}
	assertEffectTypes(t, effects, EffectTrackerLink, EffectTrackerWorkpad, EffectTrackerTransition)
}

func TestPRPublishedWithoutGitHubStillMovesIssue(t *testing.T) {
	start := tracked(deliveryState(state.OrderInReview, 0))
	next, effects, err := Reduce(start, prPublished(map[string]any{"order_id": deliveryOrderID, "pr_number": 0}))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	if d := next.Orders[deliveryOrderID].Delivery; d.PRNumber != 0 {
		t.Fatalf("delivery = %+v, want no PR", *d)
	}
	assertEffectTypes(t, effects, EffectTrackerTransition)
}

func TestPRPublishedOutsideReviewOrForOtherPR(t *testing.T) {
	// The order left review (approved, landing) before publish finished.
	_, effects, err := Reduce(tracked(deliveryState(state.OrderLanding, 7)), prPublished(map[string]any{"order_id": deliveryOrderID, "pr_number": 7}))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	assertEffectTypes(t, effects)

	current := tracked(deliveryState(state.OrderInReview, 7))
	next, effects, err := Reduce(current, prPublished(map[string]any{"order_id": deliveryOrderID, "pr_number": 9}))
	if err != nil || len(effects) != 0 || !reflect.DeepEqual(next, current) {
		t.Fatalf("pr_published for another PR changed state or emitted %d effects (err %v)", len(effects), err)
	}
}

func effectFailed(effectType EffectType, retryAt time.Time) ingest.StateEvent {
	return mustStateEvent(12, ingest.EventEffectFailed, map[string]any{
		"effect_id": "e1", "order_id": deliveryOrderID, "type": effectType,
		"error": "gh: HTTP 502", "retry_at": retryAt,
	}, fixtureTime())
}

func TestPermanentPublishFailureRecordsErrorOnly(t *testing.T) {
	start := tracked(deliveryState(state.OrderInReview, 7))

	next, effects, err := Reduce(start, effectFailed(EffectPublishPR, time.Time{}))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	assertEffectTypes(t, effects) // no tracker transition
	if got := next.Orders[deliveryOrderID].Delivery.LastPublishError; got != "gh: HTTP 502" {
		t.Fatalf("last_publish_error = %q", got)
	}

	for name, event := range map[string]ingest.StateEvent{
		"a failure that will retry": effectFailed(EffectPublishPR, fixtureTime().Add(time.Minute)),
		"another effect":            effectFailed(EffectPushBranch, time.Time{}),
	} {
		next, _, err := Reduce(start, event)
		if err != nil || next.Orders[deliveryOrderID].Delivery.LastPublishError != "" {
			t.Fatalf("%s: last_publish_error = %q (err %v), want empty", name, next.Orders[deliveryOrderID].Delivery.LastPublishError, err)
		}
	}
}

func TestGitHubEffectPayloads(t *testing.T) {
	_, effects, err := Reduce(tracked(deliveryState(state.OrderInReview, 7)), mustStateEvent(12, ingest.EventIssueCancelledExternal, map[string]any{
		"order_id": deliveryOrderID,
	}, fixtureTime()))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	assertEffectTypes(t, effects, EffectTrackerWorkpad, EffectGitHubClosePR, EffectDeleteBranch)
	if got := decodePayload[GitHubClosePRPayload](t, effects[1]); got != (GitHubClosePRPayload{OrderID: deliveryOrderID, PRNumber: 7}) {
		t.Fatalf("close payload = %+v", got)
	}
	if got := decodePayload[DeleteBranchPayload](t, effects[2]); got != (DeleteBranchPayload{OrderID: deliveryOrderID, Branch: "polaris/d1"}) {
		t.Fatalf("delete payload = %+v", got)
	}
}
