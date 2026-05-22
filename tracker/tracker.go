// Package tracker is the typed boundary between Polaris and an issue tracker.
// One tracker issue is one order: its Key is the order ID. Implementations
// live in subpackages (tracker/local; tracker/linear from phase 30) and are
// chosen from config when the loop starts.
package tracker

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Tracker reads and writes issues in one tracker. Every write converges: it
// does nothing when the issue already holds the requested value, so a retried
// call is safe.
type Tracker interface {
	// ListEligible returns the issues Polaris may schedule.
	ListEligible(ctx context.Context) ([]Issue, error)
	// Get returns the issues with the given keys, in any state. Keys the
	// tracker does not know are left out of the result.
	Get(ctx context.Context, keys []string) ([]Issue, error)
	// Transition moves an issue to state. It returns ErrNotFound when the
	// tracker has no issue for ref.
	Transition(ctx context.Context, ref Ref, state IssueState) error
	// UpsertWorkpad creates or replaces the issue's single Polaris workpad
	// comment, the one containing WorkpadMarker.
	UpsertWorkpad(ctx context.Context, ref Ref, markdown string) error
	// AttachLink attaches url to the issue, once per url.
	AttachLink(ctx context.Context, ref Ref, url, title string) error
}

// WorkpadMarker marks the one comment per issue that Polaris owns. Workpad
// markdown must contain it; UpsertWorkpad finds the comment to replace by it.
const WorkpadMarker = "<!-- polaris:workpad -->"

// Ref identifies one issue. Key is the human-facing identifier (the order
// ID, e.g. "12" or "ENG-12"); ID is the tracker's own identifier, which may
// equal Key.
type Ref struct {
	ID  string
	Key string
}

// IssueState is a tracker state normalized across trackers.
type IssueState string

const (
	IssueTodo       IssueState = "todo"
	IssueInProgress IssueState = "in_progress"
	IssueInReview   IssueState = "in_review"
	IssueMerging    IssueState = "merging"
	IssueRework     IssueState = "rework"
	IssueBlocked    IssueState = "blocked"
	IssueDone       IssueState = "done"
	IssueCancelled  IssueState = "cancelled"
	// IssueOther is a tracker state with no normalized meaning, such as
	// Linear's backlog or triage.
	IssueOther IssueState = "other"
)

// Valid reports whether s is one of the normalized states.
func (s IssueState) Valid() bool {
	switch s {
	case IssueTodo, IssueInProgress, IssueInReview, IssueMerging, IssueRework,
		IssueBlocked, IssueDone, IssueCancelled, IssueOther:
		return true
	}
	return false
}

// Terminal reports whether no more work happens on an issue in state s.
func (s IssueState) Terminal() bool {
	return s == IssueDone || s == IssueCancelled
}

// Issue is one tracker issue, as the scheduler sees it in mise.json.
type Issue struct {
	// Key is the order ID ("id" in mise.json).
	Key string `json:"id"`
	// ID is the tracker's own identifier.
	ID          string     `json:"tracker_id,omitempty"`
	Title       string     `json:"title"`
	Description string     `json:"description,omitempty"`
	State       IssueState `json:"state"`
	// StateChangedAt is when State last changed, when the tracker records
	// it. It stays out of mise.json so an unchanged backlog keeps the same
	// mise content.
	StateChangedAt time.Time `json:"-"`
	Labels         []string  `json:"labels,omitempty"`
	// Priority is the tracker's priority; 0 means none.
	Priority  int      `json:"priority,omitempty"`
	BlockedBy []string `json:"blocked_by,omitempty"`
	URL       string   `json:"url,omitempty"`
	// Plan is the plan overview path, relative to the project root.
	Plan string `json:"plan,omitempty"`
	// Meta holds tracker-specific facts, such as the local tracker's
	// section and estimate.
	Meta map[string]string `json:"meta,omitempty"`
}

// Ref returns the reference that addresses this issue in its tracker.
func (i Issue) Ref() Ref {
	return Ref{ID: i.ID, Key: i.Key}
}

// ErrNotFound reports an issue the tracker does not have.
var ErrNotFound = errors.New("tracker issue not found")

// ErrUnauthorized reports credentials the tracker rejected.
var ErrUnauthorized = errors.New("tracker credentials rejected")

// ErrRateLimited reports a request the tracker refused until RetryAt.
type ErrRateLimited struct {
	RetryAt time.Time
}

func (e ErrRateLimited) Error() string {
	if e.RetryAt.IsZero() {
		return "tracker rate limit reached"
	}
	return fmt.Sprintf("tracker rate limit reached; retry at %s", e.RetryAt.UTC().Format(time.RFC3339))
}
