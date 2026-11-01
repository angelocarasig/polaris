// Package tracker is the typed boundary between Polaris and an issue tracker.
// One tracker issue is one order: its Key is the order ID. Implementations
// live in subpackages (tracker/local; tracker/linear from phase 30) and are
// chosen from config when the loop starts.
package tracker

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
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
	// Create files a new issue, opted in to Polaris so the loop schedules
	// it. A repeat with the same CreateInput.RequestID returns the issue the
	// first call filed instead of filing another. Input that fails
	// NormalizeCreate returns an error wrapping ErrInvalidCreate.
	Create(ctx context.Context, in CreateInput) (Issue, error)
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

// HoldPRLabel is the issue label that starts its order with the PR held:
// the work stays local until the user raises the PR.
const HoldPRLabel = "no-pr"

// HoldsPR reports whether the issue carries HoldPRLabel, in any case.
func HoldsPR(issue Issue) bool {
	for _, label := range issue.Labels {
		if strings.EqualFold(strings.TrimSpace(label), HoldPRLabel) {
			return true
		}
	}
	return false
}

// Ref returns the reference that addresses this issue in its tracker.
func (i Issue) Ref() Ref {
	return Ref{ID: i.ID, Key: i.Key}
}

// Limits on a new issue, checked by NormalizeCreate.
const (
	// MaxTitleLength is the longest title, in characters.
	MaxTitleLength = 256
	// MaxDescriptionLength is the longest description, in characters.
	MaxDescriptionLength = 10000
	// MaxLabels is the most labels a new issue may ask for, besides the
	// tracker's opt-in label.
	MaxLabels = 10
	// MaxLabelLength is the longest label name, in characters.
	MaxLabelLength = 64
	// MaxPriority is the lowest priority: priorities run 1 (urgent) to 4
	// (low), and 0 is none, as in Linear.
	MaxPriority = 4
	// MaxRequestIDLength is the longest CreateInput.RequestID.
	MaxRequestIDLength = 128
)

// CreateInput is a new issue to file.
type CreateInput struct {
	// RequestID makes Create idempotent: a retry with the same RequestID
	// returns the issue the first call filed. Empty means no retry safety.
	RequestID   string   `json:"request_id,omitempty"`
	Title       string   `json:"title"`
	Description string   `json:"description,omitempty"`
	Labels      []string `json:"labels,omitempty"`
	// Priority is 0 (none) or 1 (urgent) to 4 (low).
	Priority int `json:"priority,omitempty"`
	// Backlog files the issue where Polaris does not pick it up until
	// someone moves it on, such as a cleanup the chronicler leaves for
	// later: Linear's backlog state, the local tracker's Parked section.
	Backlog bool `json:"backlog,omitempty"`
}

// ErrInvalidCreate reports a new issue the tracker refuses to file as given.
// Retrying the same input cannot succeed.
var ErrInvalidCreate = errors.New("new issue invalid")

// NormalizeCreate returns in cleaned up for filing, or an error wrapping
// ErrInvalidCreate. The title is collapsed to one line, so it can never
// spill into a second backlog line; the description keeps its line breaks
// but no other control characters; labels are trimmed and deduplicated
// case-insensitively.
func NormalizeCreate(in CreateInput) (CreateInput, error) {
	out := CreateInput{Priority: in.Priority, Backlog: in.Backlog}

	out.RequestID = strings.TrimSpace(in.RequestID)
	if n := len(out.RequestID); n > MaxRequestIDLength {
		return CreateInput{}, invalidCreate("request ID is %d characters, over the %d limit", n, MaxRequestIDLength)
	}
	for _, r := range out.RequestID {
		if !isRequestIDRune(r) {
			return CreateInput{}, invalidCreate("request ID has character %q outside letters, digits and ._:-", r)
		}
	}

	if !utf8.ValidString(in.Title) || !utf8.ValidString(in.Description) {
		return CreateInput{}, invalidCreate("title or description is not valid UTF-8")
	}
	out.Title = strings.Join(strings.Fields(in.Title), " ")
	switch n := utf8.RuneCountInString(out.Title); {
	case n == 0:
		return CreateInput{}, invalidCreate("title empty")
	case n > MaxTitleLength:
		return CreateInput{}, invalidCreate("title is %d characters, over the %d limit", n, MaxTitleLength)
	}
	if hasControl(out.Title, "") {
		return CreateInput{}, invalidCreate("title has a control character")
	}

	out.Description = strings.TrimSpace(strings.ReplaceAll(in.Description, "\r\n", "\n"))
	if n := utf8.RuneCountInString(out.Description); n > MaxDescriptionLength {
		return CreateInput{}, invalidCreate("description is %d characters, over the %d limit", n, MaxDescriptionLength)
	}
	if hasControl(out.Description, "\n\t") {
		return CreateInput{}, invalidCreate("description has a control character")
	}

	seen := make(map[string]bool, len(in.Labels))
	for _, raw := range in.Labels {
		if !utf8.ValidString(raw) {
			return CreateInput{}, invalidCreate("label is not valid UTF-8")
		}
		label := strings.TrimSpace(raw)
		switch n := utf8.RuneCountInString(label); {
		case n == 0:
			return CreateInput{}, invalidCreate("label empty")
		case n > MaxLabelLength:
			return CreateInput{}, invalidCreate("label %q is %d characters, over the %d limit", label, n, MaxLabelLength)
		}
		if hasControl(label, "") {
			return CreateInput{}, invalidCreate("label %q has a control character", label)
		}
		if folded := strings.ToLower(label); !seen[folded] {
			seen[folded] = true
			out.Labels = append(out.Labels, label)
		}
	}
	if n := len(out.Labels); n > MaxLabels {
		return CreateInput{}, invalidCreate("%d labels, over the %d limit", n, MaxLabels)
	}

	if out.Priority < 0 || out.Priority > MaxPriority {
		return CreateInput{}, invalidCreate("priority %d outside 0 (none) to %d (low)", out.Priority, MaxPriority)
	}
	return out, nil
}

func invalidCreate(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidCreate, fmt.Sprintf(format, args...))
}

// hasControl reports whether s has a control or line-breaking character
// other than those in allowed.
func hasControl(s, allowed string) bool {
	for _, r := range s {
		if strings.ContainsRune(allowed, r) {
			continue
		}
		if unicode.IsControl(r) || r == ' ' || r == ' ' {
			return true
		}
	}
	return false
}

func isRequestIDRune(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		return true
	}
	return strings.ContainsRune("._:-", r)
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

// BackoffUntil implements the backoff contract BackoffUntil reads.
func (e ErrRateLimited) BackoffUntil() time.Time { return e.RetryAt }

// BackoffUntil reports when a tracker that refused a request will take
// requests again: a rate limit (ErrRateLimited) or an outage the tracker
// backs off from. Such an error says nothing about the request itself, so a
// caller should wait until then rather than count it as a failed attempt.
// It reports false for any other error, or one with no time.
func BackoffUntil(err error) (time.Time, bool) {
	var backoff interface{ BackoffUntil() time.Time }
	if !errors.As(err, &backoff) {
		return time.Time{}, false
	}
	until := backoff.BackoffUntil()
	return until, !until.IsZero()
}
