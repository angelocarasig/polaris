package ingest

import (
	"encoding/json"
	"time"
)

// EventID is the ingestion sequence number assigned by the ingestion arbiter.
type EventID uint64

// EventSource identifies the ingress source for a canonical event.
type EventSource string

const (
	SourceControl   EventSource = "control"
	SourceScheduler EventSource = "scheduler"
	SourceRuntime   EventSource = "runtime"
	SourceInternal  EventSource = "internal"
)

// EventType identifies the canonical event type.
type EventType string

const (
	EventControlReceived   EventType = "control_received"
	EventSchedulePromoted  EventType = "schedule_promoted"
	EventDispatchRequested EventType = "dispatch_requested"
	EventDispatchCompleted EventType = "dispatch_completed"

	EventStageCompleted EventType = "stage_completed"
	EventStageFailed    EventType = "stage_failed"
	// EventStageReviewParked parks a stage for a human (park-review, or a
	// blocking stage message) until advance, skip or requeue resolves it.
	EventStageReviewParked EventType = "stage_review_parked"
	EventOrderCompleted    EventType = "order_completed"
	EventOrderFailed       EventType = "order_failed"
	EventOrderCreated      EventType = "order_created"
	EventOrderAmended      EventType = "order_amended"
	EventOrderEdited       EventType = "order_edited"
	EventOrderCancelled    EventType = "order_cancelled"
	EventOrderRequeued     EventType = "order_requeued"
	EventOrdersReordered   EventType = "orders_reordered"
	EventStageAdded        EventType = "stage_added"
	EventOrderRemoved      EventType = "order_removed"

	// EventStageReset and EventOrderArchived are emitted by startup
	// reconciliation.
	EventStageReset    EventType = "stage_reset"
	EventOrderArchived EventType = "order_archived"

	EventModeChanged    EventType = "mode_changed"
	EventSessionAdopted EventType = "session_adopted"

	// EventEffectCompleted and EventEffectFailed report effect executor
	// results back to the main goroutine.
	EventEffectCompleted EventType = "effect_completed"
	EventEffectFailed    EventType = "effect_failed"

	// EventOrderBranchCreated records the branch an order's worktree uses,
	// emitted by the loop on the order's first dispatch.
	EventOrderBranchCreated EventType = "order_branch_created"

	// PR lifecycle events for delivered orders. The external poller emits
	// them from GitHub and tracker observations.
	EventPROpened               EventType = "pr_opened"
	EventPRUpdated              EventType = "pr_updated"
	EventPRMerged               EventType = "pr_merged"
	EventPRClosed               EventType = "pr_closed"
	EventIssueCancelledExternal EventType = "issue_cancelled_external"
	// EventPRPublished is publish_pr's follow-up: the PR is ready for
	// review with its proof attached, or there is no GitHub to publish to.
	EventPRPublished EventType = "pr_published"

	// Review round events: the reviewer approved the order's PR or asked for
	// rework, observed from the tracker.
	EventReviewApprovedExternal EventType = "review_approved_external"
	EventReviewReworkExternal   EventType = "review_rework_external"

	// EventReviewActionRequested is a reviewer's Approve, Request changes or
	// Close from the Polaris UI. The reducer turns it into tracker and
	// GitHub effects; the resulting state change arrives from the poller.
	EventReviewActionRequested EventType = "review_action_requested"
	// EventReviewCommentPosted is github_pr_comment's follow-up: the
	// reviewer's rework comment is on the PR, so the issue may move to
	// Rework.
	EventReviewCommentPosted EventType = "review_comment_posted"
	// EventPublishRetryRequested re-plans publish_pr for an order in review
	// whose last publish failed for good.
	EventPublishRetryRequested EventType = "publish_retry_requested"
	// EventPRHoldSet turns an order's PR hold on or off from the UI.
	EventPRHoldSet EventType = "pr_hold_set"

	// EventMainAdvanced reports a new head of the delivery base branch on
	// the remote. Open delivery orders are rebased onto it.
	EventMainAdvanced EventType = "main_advanced"
	// EventRebaseCompleted and EventRebaseConflicted are rebase_order's
	// follow-ups: the order branch was rebased and pushed, or the rebase
	// stopped on a conflict and was aborted.
	EventRebaseCompleted  EventType = "rebase_completed"
	EventRebaseConflicted EventType = "rebase_conflicted"

	// EventIssueCreateRequested asks for a new tracker issue (the UI's New
	// issue dialog). It plans a tracker_create effect keyed by its request
	// ID; no order exists until the next sync schedules the issue.
	EventIssueCreateRequested EventType = "issue_create_requested"

	// Agent events follow one role agent of an order, keyed by order and
	// agent ID. EventAgentRequested queues it and plans its worktree and
	// session; the others record its session starting, its report, its
	// end, and the driver steering or stopping it.
	EventAgentRequested EventType = "agent_requested"
	EventAgentStarted   EventType = "agent_started"
	EventAgentReported  EventType = "agent_reported"
	EventAgentFinished  EventType = "agent_finished"
	EventAgentFailed    EventType = "agent_failed"
	EventAgentStopped   EventType = "agent_stopped"
	EventAgentSteered   EventType = "agent_steered"
	// EventAgentResumed records a session started, resuming the agent's
	// conversation, because the one before exited without a report.
	EventAgentResumed EventType = "agent_resumed"
	// EventAgentReopened queues a finished agent again with a message, such
	// as a teacher's corrections to its student: its next session resumes
	// its conversation on the same branch, and it must report again.
	EventAgentReopened EventType = "agent_reopened"
	// EventAgentDiscarded records that an agent's unmerged sub-branch work
	// was given up: a failed or stopped agent's, or a finished agent's the
	// driver rejected. Its worktree and branch were removed, and it cannot
	// be reopened.
	EventAgentDiscarded EventType = "agent_discarded"
	// EventDriverReady records `polaris order ready`: the driver session
	// named finished the order, so its drive stage completes when it ends.
	EventDriverReady EventType = "driver_ready"
	// EventDriverParked records that the ready driver's session is kept
	// open, idle, while its order is in review; EventDriverEnded that it
	// ended.
	EventDriverParked EventType = "driver_parked"
	EventDriverEnded  EventType = "driver_ended"
	// EventReviewSteered records a steer to the driver of an order in
	// review: the order goes back to work in a new review round, with no PR
	// comment or tracker Rework needed.
	EventReviewSteered EventType = "review_steered"
	// EventIssueDoneExternal records that the tracker issue of an order in
	// review with no PR was marked done outside Polaris.
	EventIssueDoneExternal EventType = "issue_done_external"

	// Simulator events follow the leases on clones of the golden simulator,
	// shared by every order. EventSimCapacitySet records [proof.ios]
	// simulators; EventSimRequested queues a lease, which gets a slot in
	// request order; EventSimCloned and EventSimCloneFailed record the
	// loop's clone; EventSimLost fails a held lease whose clone is gone;
	// EventSimReleased ends a lease.
	EventSimCapacitySet EventType = "sim_capacity_set"
	EventSimRequested   EventType = "sim_requested"
	EventSimCloned      EventType = "sim_cloned"
	EventSimCloneFailed EventType = "sim_clone_failed"
	EventSimLost        EventType = "sim_lost"
	EventSimReleased    EventType = "sim_released"
)

var allEventTypes = []EventType{
	EventControlReceived,
	EventSchedulePromoted,
	EventDispatchRequested,
	EventDispatchCompleted,
	EventStageCompleted,
	EventStageFailed,
	EventStageReviewParked,
	EventOrderCompleted,
	EventOrderFailed,
	EventOrderCreated,
	EventOrderAmended,
	EventOrderEdited,
	EventOrderCancelled,
	EventOrderRequeued,
	EventOrdersReordered,
	EventStageAdded,
	EventOrderRemoved,
	EventStageReset,
	EventOrderArchived,
	EventModeChanged,
	EventSessionAdopted,
	EventEffectCompleted,
	EventEffectFailed,
	EventOrderBranchCreated,
	EventPROpened,
	EventPRUpdated,
	EventPRMerged,
	EventPRClosed,
	EventIssueCancelledExternal,
	EventPRPublished,
	EventReviewApprovedExternal,
	EventReviewReworkExternal,
	EventReviewActionRequested,
	EventReviewCommentPosted,
	EventPublishRetryRequested,
	EventPRHoldSet,
	EventMainAdvanced,
	EventRebaseCompleted,
	EventRebaseConflicted,
	EventIssueCreateRequested,
	EventAgentRequested,
	EventAgentStarted,
	EventAgentReported,
	EventAgentFinished,
	EventAgentFailed,
	EventAgentStopped,
	EventAgentSteered,
	EventAgentResumed,
	EventAgentReopened,
	EventAgentDiscarded,
	EventDriverReady,
	EventDriverParked,
	EventDriverEnded,
	EventReviewSteered,
	EventIssueDoneExternal,
	EventSimCapacitySet,
	EventSimRequested,
	EventSimCloned,
	EventSimCloneFailed,
	EventSimLost,
	EventSimReleased,
}

var knownEventTypeSet = func() map[EventType]struct{} {
	index := make(map[EventType]struct{}, len(allEventTypes))
	for _, eventType := range allEventTypes {
		index[eventType] = struct{}{}
	}
	return index
}()

// AllEventTypes returns a copy of the canonical event type registry.
func AllEventTypes() []EventType {
	out := make([]EventType, len(allEventTypes))
	copy(out, allEventTypes)
	return out
}

// IsKnownEventType reports whether eventType is part of the canonical registry.
func IsKnownEventType(eventType EventType) bool {
	_, ok := knownEventTypeSet[eventType]
	return ok
}

// StateEvent is the canonical state-event envelope.
type StateEvent struct {
	ID             EventID         `json:"id"`
	Source         string          `json:"source"`
	Type           string          `json:"type"`
	Timestamp      time.Time       `json:"timestamp"`
	Payload        json.RawMessage `json:"payload"`
	IdempotencyKey string          `json:"idempotency_key"`
	DedupReason    string          `json:"dedup_reason"`
	Applied        bool            `json:"applied"`
}

// InputEnvelope is raw external input before normalization.
type InputEnvelope struct {
	Source     string          `json:"source"`
	RawPayload json.RawMessage `json:"raw_payload"`
	ReceivedAt time.Time       `json:"received_at"`
}

// IngestStats tracks ingestion counters.
type IngestStats struct {
	TotalEvents   uint64 `json:"total_events"`
	DedupedEvents uint64 `json:"deduped_events"`
	AppliedEvents uint64 `json:"applied_events"`
}
