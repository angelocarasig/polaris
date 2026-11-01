package state

import "time"

// StageKind classifies what a stage does in the delivery pipeline.
// The zero value means StageKindWork.
type StageKind string

const (
	StageKindWork  StageKind = "work"
	StageKindProof StageKind = "proof"
	// StageKindDrive is the driver: the one stage of a delivery order,
	// which runs the order's agents, and runs again on each rework round.
	StageKindDrive   StageKind = "drive"
	StageKindLand    StageKind = "land"
	StageKindResolve StageKind = "resolve"
)

// RewritesBranch reports whether a stage of this kind rebases the order
// branch, so no writer agent may work on it at the same time.
func (k StageKind) RewritesBranch() bool {
	return k == StageKindLand || k == StageKindResolve
}

// OrderDeliveryNode records an order's branch, PR and tracker link.
// The proof manifest path is derived from paths.Layout.ProofState, not stored.
type OrderDeliveryNode struct {
	Branch  string `json:"branch"`
	BaseSHA string `json:"base_sha"`
	// HeadSHA is set only by local events (stage_completed, rebase_completed),
	// never by GitHub observations.
	HeadSHA  string `json:"head_sha"`
	PRNumber int    `json:"pr_number,omitempty"`
	PRURL    string `json:"pr_url,omitempty"`
	PRDraft  bool   `json:"pr_draft,omitempty"`
	// ReviewRound counts review cycles; 0 is the original pipeline.
	ReviewRound       int        `json:"review_round"`
	ReviewRequestedAt time.Time  `json:"review_requested_at,omitzero"`
	Tracker           TrackerRef `json:"tracker,omitzero"`
	// LastExternalState and LastExternalRound record the last tracker state
	// applied, so an external event applies at most once per round.
	LastExternalState string `json:"last_external_state,omitempty"`
	LastExternalRound int    `json:"last_external_round,omitempty"`
	LastLandError     string `json:"last_land_error,omitempty"`
	// SyncPending marks an order that owes a rebase onto a new main head.
	// Dispatch holds the order until rebase_completed or rebase_conflicted
	// clears it.
	SyncPending bool `json:"sync_pending,omitempty"`
	// ProofLinks are the GitHub URLs of the proof the last publish uploaded,
	// shown on the tracker workpad.
	ProofLinks []ProofLink `json:"proof_links,omitempty"`
	// LastPublishError is the error of the last publish_pr that failed for
	// good; a later successful publish clears it.
	LastPublishError string `json:"last_publish_error,omitempty"`
	// ReviewAction is the last review action requested from the Polaris UI.
	// It is sent to the tracker and GitHub as effects; until the poller
	// sees the result, the order stays in review in the same round.
	ReviewAction ReviewActionRequest `json:"review_action,omitzero"`
	// LastReviewActionError is the error of the last review action whose
	// tracker or GitHub effect failed for good. The next request clears it.
	LastReviewActionError string `json:"last_review_action_error,omitempty"`
	// HoldPR keeps the order off GitHub: no draft PR opens, nothing is
	// pushed, and finishing the pipeline does not publish. The work stays
	// on the local branch, reviewable in the UI. Releasing it raises the PR.
	HoldPR bool `json:"hold_pr"`
}

// Offline reports whether the order is held with no PR yet, so nothing of
// it is on GitHub and nothing should be pushed.
func (d *OrderDeliveryNode) Offline() bool {
	return d != nil && d.HoldPR && d.PRNumber <= 0
}

// ReviewActionRequest records a reviewer's action on an order in review.
// When one of its effects fails for good, Action is cleared so the reviewer
// can act again, and Attempt counts up so the retry's effects get IDs the
// ledger does not already hold.
type ReviewActionRequest struct {
	Action  ReviewAction `json:"action"`
	Round   int          `json:"round"`
	Attempt int          `json:"attempt,omitempty"`
}

// ReviewAction is what the reviewer decided in the Polaris UI.
type ReviewAction string

const (
	// ReviewActionApprove moves the tracker issue to Merging.
	ReviewActionApprove ReviewAction = "approve"
	// ReviewActionRework posts the reviewer's comment on the PR, then moves
	// the issue to Rework.
	ReviewActionRework ReviewAction = "rework"
	// ReviewActionClose cancels the issue and closes the PR.
	ReviewActionClose ReviewAction = "close"
)

// Valid reports whether a is a known review action.
func (a ReviewAction) Valid() bool {
	switch a {
	case ReviewActionApprove, ReviewActionRework, ReviewActionClose:
		return true
	}
	return false
}

// ActionRequestedFor reports whether a review action was already requested
// in round.
func (d *OrderDeliveryNode) ActionRequestedFor(round int) bool {
	return d != nil && d.ReviewAction.Action != "" && d.ReviewAction.Round == round
}

// ProofLink is one piece of proof uploaded to the order's PR.
type ProofLink struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

// TrackerRef identifies the tracker issue an order delivers.
type TrackerRef struct {
	Provider string `json:"provider"`
	ID       string `json:"id"`
	Key      string `json:"key"`
	URL      string `json:"url,omitempty"`
}
