package reducer

import (
	"fmt"
	"maps"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/angelocarasig/polaris/internal/state"
)

// extraPromptMaxRunes is the longest extra_prompt a stage may carry. It
// matches the limit orderx applies to scheduled stages.
const extraPromptMaxRunes = 1000

// SynthesizeRework returns the order's stages followed by a revise stage for
// the next review round and fresh clones of the original proof stages. The
// revise prompt carries the round, PR number and review request time, so the
// revise skill can re-read the full feedback from GitHub; summary is trimmed
// to keep the prompt within extraPromptMaxRunes. order must have Delivery.
func SynthesizeRework(order state.OrderNode, summary string) []state.StageNode {
	round := order.Delivery.ReviewRound + 1
	stages := appendStage(cloneStageNodes(order.Stages), state.StageNode{
		Kind:        state.StageKindRevise,
		TaskKey:     "revise",
		Skill:       "revise",
		ExtraPrompt: reworkPrompt(round, order.Delivery.PRNumber, order.Delivery.ReviewRequestedAt, summary),
		ReviewRound: round,
	})
	return appendProofClones(stages, order.Stages, round)
}

// SynthesizeLand returns the order's stages followed by a land stage for the
// current review round. order must have Delivery.
func SynthesizeLand(order state.OrderNode) []state.StageNode {
	return appendStage(cloneStageNodes(order.Stages), state.StageNode{
		Kind:        state.StageKindLand,
		TaskKey:     "land",
		Skill:       "land",
		ReviewRound: order.Delivery.ReviewRound,
	})
}

// SynthesizeResolve returns the order's stages followed by a resolve stage and
// fresh clones of the original proof stages, all in the current review
// round. order must have Delivery.
func SynthesizeResolve(order state.OrderNode) []state.StageNode {
	round := order.Delivery.ReviewRound
	stages := appendStage(cloneStageNodes(order.Stages), state.StageNode{
		Kind:        state.StageKindResolve,
		TaskKey:     "resolve",
		Skill:       "resolve",
		ReviewRound: round,
	})
	return appendProofClones(stages, order.Stages, round)
}

// reworkPrompt formats the revise stage's scheduling context:
// "round N · PR #<n> · feedback since <RFC3339 UTC> · <summary>". The revise
// skill compares the timestamp as a string against GitHub's UTC times.
func reworkPrompt(round, prNumber int, since time.Time, summary string) string {
	prefix := fmt.Sprintf("round %d · PR #%d · feedback since %s · ", round, prNumber, since.UTC().Format(time.RFC3339))
	summary = strings.Join(strings.Fields(summary), " ")
	return strings.TrimSpace(prefix + truncateRunes(summary, extraPromptMaxRunes-utf8.RuneCountInString(prefix)))
}

// truncateRunes shortens s to at most limit runes, marking a cut with an
// ellipsis.
func truncateRunes(s string, limit int) string {
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	if limit <= 0 {
		return ""
	}
	runes := []rune(s)
	return strings.TrimSpace(string(runes[:limit-1])) + "…"
}

// appendStage appends stage at the next index as a pending stage.
func appendStage(stages []state.StageNode, stage state.StageNode) []state.StageNode {
	stage.StageIndex = len(stages)
	stage.Status = state.StagePending
	return append(stages, stage)
}

// appendProofClones appends a fresh copy of every original (round 0) proof
// stage in source, tagged with round.
func appendProofClones(stages, source []state.StageNode, round int) []state.StageNode {
	for _, stage := range source {
		if stage.Kind != state.StageKindProof || stage.ReviewRound != 0 {
			continue
		}
		stage.Extra = maps.Clone(stage.Extra)
		stage.Attempts = nil
		stage.Merge = nil
		stage.ReviewRound = round
		stages = appendStage(stages, stage)
	}
	return stages
}
