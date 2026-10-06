package reducer

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/angelocarasig/polaris/delivery"
	"github.com/angelocarasig/polaris/internal/ingest"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/internal/stringx"
	"github.com/angelocarasig/polaris/tracker"
)

// TrackerTransitionPayload is the payload of a tracker_transition effect:
// move the order's tracker issue to To.
type TrackerTransitionPayload struct {
	OrderID    string             `json:"order_id"`
	TrackerRef state.TrackerRef   `json:"tracker_ref"`
	To         tracker.IssueState `json:"to"`
}

// TrackerWorkpadPayload is the payload of a tracker_workpad effect: replace
// the issue's workpad comment with Workpad, as it stood when the effect was
// planned.
type TrackerWorkpadPayload struct {
	OrderID    string           `json:"order_id"`
	TrackerRef state.TrackerRef `json:"tracker_ref"`
	Workpad    delivery.Workpad `json:"workpad"`
}

// TrackerLinkPayload is the payload of a tracker_link effect: attach URL to
// the issue.
type TrackerLinkPayload struct {
	OrderID    string           `json:"order_id"`
	TrackerRef state.TrackerRef `json:"tracker_ref"`
	URL        string           `json:"url"`
	Title      string           `json:"title"`
}

// effectBatch collects one event's effects, numbering them in order.
type effectBatch struct {
	event   ingest.StateEvent
	effects []Effect
	// key, when set, names the effects "<key>:<type>" instead of after the
	// event, so a second event asking for the same thing plans effects the
	// ledger already holds.
	key string
}

func newEffectBatch(event ingest.StateEvent) *effectBatch {
	return &effectBatch{event: event}
}

// newKeyedEffectBatch is an effectBatch whose effect IDs derive from key.
func newKeyedEffectBatch(event ingest.StateEvent, key string) *effectBatch {
	return &effectBatch{event: event, key: key}
}

func (b *effectBatch) add(effectType EffectType, payload any) error {
	effect, err := makeEffect(b.event, len(b.effects), effectType, payload)
	if err != nil {
		return err
	}
	if b.key != "" {
		effect.EffectID = b.key + ":" + string(effectType)
	}
	b.effects = append(b.effects, effect)
	return nil
}

// orderTrackerRef returns the tracker issue an order delivers, if it has one.
// Orders with no issue (schedule, infrastructure) plan no tracker effects.
func orderTrackerRef(order state.OrderNode) (state.TrackerRef, bool) {
	if order.Delivery == nil || strings.TrimSpace(order.Delivery.Tracker.Key) == "" {
		return state.TrackerRef{}, false
	}
	return order.Delivery.Tracker, true
}

// trackerTransition plans moving the order's issue to to. It plans nothing
// for an order with no tracker issue.
func (b *effectBatch) trackerTransition(order state.OrderNode, to tracker.IssueState) error {
	ref, ok := orderTrackerRef(order)
	if !ok {
		return nil
	}
	return b.add(EffectTrackerTransition, TrackerTransitionPayload{OrderID: order.OrderID, TrackerRef: ref, To: to})
}

// trackerWorkpad plans replacing the issue's workpad with the order as it is
// now.
func (b *effectBatch) trackerWorkpad(order state.OrderNode) error {
	ref, ok := orderTrackerRef(order)
	if !ok {
		return nil
	}
	return b.add(EffectTrackerWorkpad, TrackerWorkpadPayload{OrderID: order.OrderID, TrackerRef: ref, Workpad: orderWorkpad(order)})
}

// trackerLink plans attaching the order's PR to its issue.
func (b *effectBatch) trackerLink(order state.OrderNode) error {
	ref, ok := orderTrackerRef(order)
	if !ok || order.Delivery.PRURL == "" {
		return nil
	}
	return b.add(EffectTrackerLink, TrackerLinkPayload{
		OrderID:    order.OrderID,
		TrackerRef: ref,
		URL:        order.Delivery.PRURL,
		Title:      prLinkTitle(order),
	})
}

func prLinkTitle(order state.OrderNode) string {
	title := "Pull request"
	if order.Delivery.PRNumber > 0 {
		title = "PR #" + strconv.Itoa(order.Delivery.PRNumber)
	}
	if t := strings.TrimSpace(order.Title); t != "" {
		title += ": " + t
	}
	return title
}

// orderWorkpad snapshots the order for its workpad.
func orderWorkpad(order state.OrderNode) delivery.Workpad {
	pad := delivery.Workpad{OrderID: order.OrderID, Stages: make([]delivery.WorkpadStage, 0, len(order.Stages))}
	if order.Delivery != nil {
		pad.Round = order.Delivery.ReviewRound
		pad.PRURL = order.Delivery.PRURL
		for _, link := range order.Delivery.ProofLinks {
			pad.ProofLinks = append(pad.ProofLinks, delivery.ProofLink{Title: link.Title, URL: link.URL})
		}
	}
	// A stage a later stage re-ran is folded into that stage's row, as on
	// the issue page: its runs count as the row's earlier runs.
	supersededBy := state.SupersededBy(order.Stages)
	earlier := make([]int, len(order.Stages))
	for i, stage := range order.Stages {
		if by := supersededBy[i]; by >= 0 {
			earlier[by] += len(stage.Attempts)
		} else if len(stage.Attempts) > 1 {
			earlier[i] += len(stage.Attempts) - 1
		}
	}
	for i, stage := range order.Stages {
		if supersededBy[i] >= 0 {
			continue
		}
		kind := stage.Kind
		if kind == "" {
			kind = state.StageKindWork
		}
		note := latestAttemptError(stage)
		if note == "" && earlier[i] > 0 && supersededFrom(supersededBy, i) {
			note = fmt.Sprintf("re-run; %d earlier %s", earlier[i], plural(earlier[i], "run", "runs"))
		}
		pad.Stages = append(pad.Stages, delivery.WorkpadStage{
			Name:   stringx.FirstNonEmpty(stage.TaskKey, stage.Skill),
			Kind:   string(kind),
			Status: string(stage.Status),
			Note:   note,
		})
	}
	return pad
}

// supersededFrom reports whether some stage's row folds into stage i.
func supersededFrom(supersededBy []int, i int) bool {
	return slices.Contains(supersededBy, i)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func latestAttemptError(stage state.StageNode) string {
	if stage.Status != state.StageFailed || len(stage.Attempts) == 0 {
		return ""
	}
	return strings.TrimSpace(stage.Attempts[len(stage.Attempts)-1].Error)
}
