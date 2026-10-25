package reducer

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/angelocarasig/polaris/internal/state"
)

// proofOrder is a delivery order whose pipeline ran one work stage and two
// proof stages, in review round round.
func proofOrder(round int) state.OrderNode {
	done := []state.AttemptNode{{AttemptID: "a", Status: state.AttemptCompleted}}
	return state.OrderNode{
		OrderID: deliveryOrderID,
		Status:  state.OrderInReview,
		Stages: []state.StageNode{
			{StageIndex: 0, TaskKey: "execute", Skill: "execute", Status: state.StageCompleted, Attempts: done},
			{StageIndex: 1, TaskKey: "test-proof", Skill: "test-proof", Provider: "claude", Model: "m", Runtime: "process",
				Kind: state.StageKindProof, Status: state.StageCompleted, Attempts: done,
				Extra: map[string]json.RawMessage{"k": json.RawMessage(`1`)}},
			{StageIndex: 2, TaskKey: "docs", Skill: "docs", Kind: state.StageKindProof, Status: state.StageCompleted, Attempts: done},
		},
		Delivery: &state.OrderDeliveryNode{
			Branch:            "polaris/d1",
			PRNumber:          42,
			ReviewRound:       round,
			ReviewRequestedAt: time.Date(2026, 11, 28, 14, 4, 5, 0, time.FixedZone("AEDT", 11*3600)),
		},
	}
}

// TestSynthesizeReworkReentersTheDriver appends, to an order the scheduler
// gave a drive stage, a drive stage that re-enters the driver with the
// review feedback as its requirements.
func TestSynthesizeReworkReentersTheDriver(t *testing.T) {
	order := proofOrder(0)
	order.Stages = []state.StageNode{{StageIndex: 0, TaskKey: "drive", Skill: "drive", Provider: "claude", Model: "m", Runtime: "process",
		Kind: state.StageKindDrive, Status: state.StageCompleted}}

	stages := SynthesizeRework(order, "fix the flaky test")

	if len(stages) != 2 {
		t.Fatalf("stage count = %d, want 2", len(stages))
	}
	want := state.StageNode{
		StageIndex:  1,
		TaskKey:     "drive",
		Skill:       "drive",
		Provider:    "claude",
		Model:       "m",
		Runtime:     "process",
		Kind:        state.StageKindDrive,
		Status:      state.StagePending,
		ReviewRound: 1,
		ExtraPrompt: "rework round 1 · PR #42 · feedback since 2026-11-28T03:04:05Z · fix the flaky test",
		Synthesized: true,
	}
	if !reflect.DeepEqual(stages[1], want) {
		t.Fatalf("drive stage = %+v\nwant %+v", stages[1], want)
	}
}

// TestSynthesizeReworkRerunsTheOrdersOwnWorkStage gives an order with its
// own pipeline a fresh run of its first work stage, carrying the review
// feedback, then a fresh clone of each proof stage: no drive stage.
func TestSynthesizeReworkRerunsTheOrdersOwnWorkStage(t *testing.T) {
	order := proofOrder(0)
	original := cloneStageNodes(order.Stages)

	stages := SynthesizeRework(order, "fix the flaky test")

	if !reflect.DeepEqual(order.Stages, original) {
		t.Fatal("SynthesizeRework mutated the order's stages")
	}
	if len(stages) != 6 {
		t.Fatalf("stage count = %d, want 6", len(stages))
	}
	want := state.StageNode{
		StageIndex:  3,
		TaskKey:     "execute",
		Skill:       "execute",
		Status:      state.StagePending,
		ReviewRound: 1,
		ExtraPrompt: "rework round 1 · PR #42 · feedback since 2026-11-28T03:04:05Z · fix the flaky test",
		Synthesized: true,
	}
	if !reflect.DeepEqual(stages[3], want) {
		t.Fatalf("rework stage = %+v\nwant %+v", stages[3], want)
	}
	for i, source := range []state.StageNode{original[1], original[2]} {
		clone := stages[4+i]
		if clone.StageIndex != 4+i || clone.Status != state.StagePending || clone.ReviewRound != 1 ||
			clone.Attempts != nil || clone.TaskKey != source.TaskKey || clone.Kind != state.StageKindProof ||
			clone.Provider != source.Provider || !reflect.DeepEqual(clone.Extra, source.Extra) {
			t.Fatalf("proof clone %d = %+v, want fresh copy of %+v", i, clone, source)
		}
	}
}

// TestSynthesizeReworkClonesOnlyOriginalProof checks that a second rework
// clones the round 0 proof stages once, not the clones from round 1.
func TestSynthesizeReworkClonesOnlyOriginalProof(t *testing.T) {
	order := proofOrder(0)
	order.Stages = SynthesizeRework(order, "first")
	order.Delivery.ReviewRound = 1

	stages := SynthesizeRework(order, "second")

	if len(stages) != 9 {
		t.Fatalf("stage count = %d, want 9", len(stages))
	}
	for i, stage := range stages[6:] {
		if stage.ReviewRound != 2 || stage.StageIndex != 6+i {
			t.Fatalf("stage %d = %+v, want round 2 at index %d", 6+i, stage, 6+i)
		}
	}
	if !strings.HasPrefix(stages[6].ExtraPrompt, "rework round 2 · PR #42 · ") {
		t.Fatalf("extra_prompt = %q, want round 2", stages[6].ExtraPrompt)
	}
}

func TestReworkPromptTrimsSummaryToLimit(t *testing.T) {
	since := time.Date(2026, 11, 28, 3, 4, 5, 0, time.UTC)
	long := strings.Repeat("é feedback\n", 300)

	prompt := reworkPrompt(3, 1234, since, long)

	if got := utf8.RuneCountInString(prompt); got > extraPromptMaxRunes {
		t.Fatalf("extra_prompt has %d runes, want at most %d", got, extraPromptMaxRunes)
	}
	if !strings.HasPrefix(prompt, "rework round 3 · PR #1234 · feedback since 2026-11-28T03:04:05Z · é feedback é") {
		t.Fatalf("extra_prompt prefix = %q", prompt[:80])
	}
	if strings.Contains(prompt, "\n") || !strings.HasSuffix(prompt, "…") {
		t.Fatalf("extra_prompt should be one line ending in an ellipsis: %q", prompt[len(prompt)-20:])
	}
}

func TestReworkPromptKeepsShortSummary(t *testing.T) {
	prompt := reworkPrompt(1, 7, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), "  rename  the flag ")
	if want := "rework round 1 · PR #7 · feedback since 2026-01-02T03:04:05Z · rename the flag"; prompt != want {
		t.Fatalf("extra_prompt = %q, want %q", prompt, want)
	}
}

func TestSynthesizeLandAppendsLandStage(t *testing.T) {
	order := proofOrder(2)

	stages := SynthesizeLand(order)

	want := state.StageNode{StageIndex: 3, TaskKey: "land", Skill: "land", Kind: state.StageKindLand, Status: state.StagePending, ReviewRound: 2, Synthesized: true}
	if len(stages) != 4 || !reflect.DeepEqual(stages[3], want) {
		t.Fatalf("stages = %+v, want land appended as %+v", stages, want)
	}
}

func TestSynthesizeResolveAppendsResolveAndProofClones(t *testing.T) {
	order := proofOrder(1)

	stages := SynthesizeResolve(order)

	want := state.StageNode{StageIndex: 3, TaskKey: "resolve", Skill: "resolve", Kind: state.StageKindResolve, Status: state.StagePending, ReviewRound: 1, Synthesized: true}
	if len(stages) != 6 || !reflect.DeepEqual(stages[3], want) {
		t.Fatalf("stages = %+v, want resolve appended as %+v", stages, want)
	}
	for _, stage := range stages[4:] {
		if stage.Kind != state.StageKindProof || stage.Status != state.StagePending || stage.ReviewRound != 1 {
			t.Fatalf("proof clone = %+v, want pending proof in round 1", stage)
		}
	}
}
