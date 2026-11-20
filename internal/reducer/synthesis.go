package reducer

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/angelocarasig/polaris/internal/state"
)

// extraPromptMaxRunes is the longest extra_prompt a stage may carry. It
// matches the limit orderx applies to scheduled stages.
const extraPromptMaxRunes = 1000

// SynthesizeRework returns the order's stages followed by the stage that
// addresses the review for the next review round, then a fresh clone of
// each proof task. An order the scheduler gave a drive stage re-enters the
// driver, with the review feedback as its requirements; an order with its
// own pipeline runs its first work stage again. The prompt says it is a
// rework and carries the round, PR number and review request time, so the
// stage can re-read the full feedback from GitHub; summary is trimmed to
// keep the prompt within extraPromptMaxRunes. order must have Delivery.
func SynthesizeRework(order state.OrderNode, summary string) []state.StageNode {
	round := order.Delivery.ReviewRound + 1
	return synthesizeRound(order, reworkPrompt(round, order.Delivery.PRNumber, order.Delivery.ReviewRequestedAt, summary))
}

// synthesizeRound returns the order's stages followed by its rework source
// stage for the next review round, with extraPrompt, then a fresh clone of
// each proof task.
func synthesizeRound(order state.OrderNode, extraPrompt string) []state.StageNode {
	round := order.Delivery.ReviewRound + 1
	stages := cloneStageNodes(order.Stages)
	if source, ok := reworkSource(order.Stages); ok {
		stages = appendStage(stages, state.StageNode{
			Kind:        source.Kind,
			TaskKey:     source.TaskKey,
			Skill:       source.Skill,
			Provider:    source.Provider,
			Model:       source.Model,
			Runtime:     source.Runtime,
			ExtraPrompt: extraPrompt,
			ReviewRound: round,
		})
	}
	return appendProofClones(stages, order.Stages, round)
}

// reworkSource is the stage a rework runs again: the order's drive stage,
// or else its first work stage. Only the scheduler's stages count, so a
// rework or re-prove stage is never the source of the next.
func reworkSource(stages []state.StageNode) (state.StageNode, bool) {
	var work []state.StageNode
	for _, stage := range stages {
		if stage.Synthesized {
			continue
		}
		if stage.Kind == state.StageKindDrive {
			return stage, true
		}
		if stage.Kind == "" || stage.Kind == state.StageKindWork {
			work = append(work, stage)
		}
	}
	if len(work) == 0 {
		return state.StageNode{}, false
	}
	return work[0], true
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

// SynthesizeResolve returns the order's stages with a resolve stage in the
// current review round inserted before the first unfinished stage (at the
// end when every stage is done), so it runs next. Fresh proof clones follow
// at the end, or for a drive order a re-prove drive stage, unless a proof
// or drive stage is still to run: that already proves the branch after
// resolve. Stages shifted by the insert keep their attempts; IDs that
// name the old index are renamed to the new one, so a later dispatch of the
// stage now at that index can't reuse them. order must have Delivery and no
// busy stage.
func SynthesizeResolve(order state.OrderNode) []state.StageNode {
	round := order.Delivery.ReviewRound
	stages := cloneStageNodes(order.Stages)
	at := len(stages)
	for i, stage := range stages {
		if !stage.Status.IsTerminal() {
			at = i
			break
		}
	}
	resolve := state.StageNode{
		StageIndex:  at,
		Kind:        state.StageKindResolve,
		TaskKey:     "resolve",
		Skill:       "resolve",
		Status:      state.StagePending,
		ReviewRound: round,
		Synthesized: true,
	}
	stages = slices.Insert(stages, at, resolve)
	// A proof stage or drive stage still to run proves the resolved branch.
	provePending := false
	for i := at + 1; i < len(stages); i++ {
		renumberAttempts(&stages[i], order.OrderID, i-1, i)
		stages[i].StageIndex = i
		if !stages[i].Status.IsTerminal() {
			provePending = provePending || stages[i].Kind == state.StageKindProof || stages[i].Kind == state.StageKindDrive
		}
	}
	if provePending {
		return stages
	}
	if isDriveOrder(order) {
		return appendDriveReprove(stages, order, "resolve rebased the branch onto its base")
	}
	return appendProofClones(stages, order.Stages, round)
}

// SynthesizeReprove returns the order's stages followed by fresh clones of
// each proof task in the current review round, so proof made
// before a rebase is redone on the rebased branch. order must have Delivery.
func SynthesizeReprove(order state.OrderNode) []state.StageNode {
	return appendProofClones(cloneStageNodes(order.Stages), order.Stages, order.Delivery.ReviewRound)
}

// SynthesizeDriveReprove returns a drive order's stages followed by a drive
// stage in the current review round that re-runs the verifiers, since the
// proof the driver registered was made before the branch was rebased onto
// base. order must have Delivery and a drive stage.
func SynthesizeDriveReprove(order state.OrderNode, base, prevBase, prevHead string) []state.StageNode {
	why := "the branch was rebased onto " + base
	if prevBase != "" && prevHead != "" {
		why = fmt.Sprintf("the branch was rebased from base %s (head %s) onto base %s", prevBase, prevHead, base)
	}
	return appendDriveReprove(cloneStageNodes(order.Stages), order, why)
}

// appendDriveReprove appends to stages the drive stage that re-proves
// order, saying why its proof is out of date.
func appendDriveReprove(stages []state.StageNode, order state.OrderNode, why string) []state.StageNode {
	source, _ := reworkSource(order.Stages)
	return appendStage(stages, state.StageNode{
		Kind:        source.Kind,
		TaskKey:     source.TaskKey,
		Skill:       source.Skill,
		Provider:    source.Provider,
		Model:       source.Model,
		Runtime:     source.Runtime,
		ExtraPrompt: "re-prove after rebase · " + why + "; the proof registered before it is out of date: re-prove only what the rebase changed under it, as the drive skill's Re-prove says, then polaris order ready",
		ReviewRound: order.Delivery.ReviewRound,
	})
}

// hasPendingDrive reports whether order has a drive stage still to finish,
// such as a re-prove or rework stage, which proves the branch once it runs.
func hasPendingDrive(order state.OrderNode) bool {
	for _, stage := range order.Stages {
		if stage.Kind == state.StageKindDrive && !stage.Status.IsTerminal() {
			return true
		}
	}
	return false
}

// isDriveOrder reports whether the scheduler gave order a drive stage.
func isDriveOrder(order state.OrderNode) bool {
	for _, stage := range order.Stages {
		if stage.Kind == state.StageKindDrive {
			return true
		}
	}
	return false
}

// renumberAttempts renames stage's attempt IDs that name stage index from
// (the loop's "<order>-<index>-attempt-<n>") to name index to. Other IDs
// are kept as they are.
func renumberAttempts(stage *state.StageNode, orderID string, from, to int) {
	oldPrefix := fmt.Sprintf("%s-%d-attempt-", strings.TrimSpace(orderID), from)
	newPrefix := fmt.Sprintf("%s-%d-attempt-", strings.TrimSpace(orderID), to)
	for i := range stage.Attempts {
		if rest, ok := strings.CutPrefix(stage.Attempts[i].AttemptID, oldPrefix); ok {
			stage.Attempts[i].AttemptID = newPrefix + rest
		}
	}
}

// reworkPrompt formats the revise stage's scheduling context:
// "round N · PR #<n> · feedback since <RFC3339 UTC> · <summary>". The revise
// skill compares the timestamp as a string against GitHub's UTC times.
func reworkPrompt(round, prNumber int, since time.Time, summary string) string {
	prefix := fmt.Sprintf("rework round %d · PR #%d · feedback since %s · ", round, prNumber, since.UTC().Format(time.RFC3339))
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

// appendStage appends stage at the next index as a pending stage that
// delivery synthesized: every stage the synthesizers add but resolve goes
// through here.
func appendStage(stages []state.StageNode, stage state.StageNode) []state.StageNode {
	stage.StageIndex = len(stages)
	stage.Status = state.StagePending
	stage.Synthesized = true
	return append(stages, stage)
}

// appendProofClones appends one fresh copy per proof task in source, tagged
// with round. Each copy is of the task's latest stage, whatever its round,
// so earlier clones are never cloned again and the proof added per call
// stays one stage per task. Tasks keep the order they first appear in.
func appendProofClones(stages, source []state.StageNode, round int) []state.StageNode {
	var keys []string
	latest := map[string]state.StageNode{}
	for _, stage := range source {
		if stage.Kind != state.StageKindProof {
			continue
		}
		if _, seen := latest[stage.TaskKey]; !seen {
			keys = append(keys, stage.TaskKey)
		}
		latest[stage.TaskKey] = stage
	}
	for _, key := range keys {
		stage := latest[key]
		stage.Extra = maps.Clone(stage.Extra)
		stage.Attempts = nil
		stage.ReviewRound = round
		stages = appendStage(stages, stage)
	}
	return stages
}
