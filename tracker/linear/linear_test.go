package linear

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/tracker"
)

const testKey = "lin_api_test"

// reply is one canned response: a status, headers and a testdata file.
type reply struct {
	status  int
	headers map[string]string
	file    string
}

// recorded is one request the fake Linear received.
type recorded struct {
	auth      string
	query     string
	variables map[string]any
}

// fakeLinear serves replies in order and records each request.
type fakeLinear struct {
	t       *testing.T
	mu      sync.Mutex
	replies []reply
	got     []recorded
}

func newFakeLinear(t *testing.T, replies ...reply) (*fakeLinear, *httptest.Server) {
	t.Helper()
	fake := &fakeLinear{t: t, replies: replies}
	srv := httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(srv.Close)
	return fake, srv
}

func (f *fakeLinear) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Method != http.MethodPost {
		f.t.Errorf("method = %s, want POST", r.Method)
	}
	var body struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		f.t.Errorf("decode request: %v", err)
	}
	f.got = append(f.got, recorded{auth: r.Header.Get("Authorization"), query: body.Query, variables: body.Variables})
	if len(f.replies) == 0 {
		f.t.Errorf("unexpected request %d: %s", len(f.got), body.Query)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	next := f.replies[0]
	f.replies = f.replies[1:]
	for k, v := range next.headers {
		w.Header().Set(k, v)
	}
	w.Header().Set("Content-Type", "application/json")
	status := next.status
	if status == 0 {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	if next.file != "" {
		data, err := os.ReadFile(filepath.Join("testdata", next.file))
		if err != nil {
			f.t.Errorf("read fixture: %v", err)
		}
		_, _ = w.Write(data)
	}
}

func (f *fakeLinear) requests() []recorded {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]recorded(nil), f.got...)
}

func newTestTracker(srv *httptest.Server, opts Options, now func() time.Time) *Tracker {
	client := &Client{BaseURL: srv.URL, HTTP: srv.Client(), APIKey: testKey, now: now}
	return New(client, opts)
}

func teamOptions() Options {
	return Options{Team: "ENG", Label: "polaris", EligibleStates: []string{"Todo"}}
}

// jsonValue round-trips v through JSON so it compares with decoded variables.
func jsonValue(t *testing.T, v any) any {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func keys(issues []tracker.Issue) []string {
	out := make([]string, 0, len(issues))
	for _, issue := range issues {
		out = append(out, issue.Key)
	}
	return out
}

func TestListEligibleFiltersAndPages(t *testing.T) {
	fake, srv := newFakeLinear(t, reply{file: "issues_page1.json"}, reply{file: "issues_page2.json"})
	tr := newTestTracker(srv, teamOptions(), nil)

	issues, err := tr.ListEligible(context.Background())
	if err != nil {
		t.Fatalf("ListEligible: %v", err)
	}
	// ENG-2 has an open blocker; ENG-3's blockers are completed and
	// canceled, and its "related" relation does not block.
	if got, want := keys(issues), []string{"ENG-1", "ENG-3", "ENG-4"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("keys = %v, want %v", got, want)
	}

	wantFirst := tracker.Issue{
		Key:         "ENG-1",
		ID:          "0b5e6a6e-1111-4c3a-9d1e-000000000001",
		Title:       "Add login screen",
		Description: "Build the login screen.",
		State:       tracker.IssueTodo,
		Labels:      []string{"Polaris", "ios"},
		Priority:    2,
		URL:         "https://linear.app/acme/issue/ENG-1/add-login-screen",
	}
	if !reflect.DeepEqual(issues[0], wantFirst) {
		t.Fatalf("ENG-1 = %#v, want %#v", issues[0], wantFirst)
	}
	if issues[1].BlockedBy != nil {
		t.Fatalf("ENG-3 BlockedBy = %v, want none", issues[1].BlockedBy)
	}

	reqs := fake.requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	wantFilter := jsonValue(t, map[string]any{
		"team":   map[string]any{"key": map[string]any{"eq": "ENG"}},
		"labels": map[string]any{"some": map[string]any{"name": map[string]any{"eqIgnoreCase": "polaris"}}},
		"state":  map[string]any{"name": map[string]any{"in": []string{"Todo"}}},
	})
	for i, req := range reqs {
		if req.auth != testKey {
			t.Fatalf("request %d Authorization = %q, want the bare key", i, req.auth)
		}
		if !reflect.DeepEqual(req.variables["filter"], wantFilter) {
			t.Fatalf("request %d filter = %#v, want %#v", i, req.variables["filter"], wantFilter)
		}
		if req.variables["first"] != float64(pageSize) {
			t.Fatalf("request %d first = %v, want %d", i, req.variables["first"], pageSize)
		}
		for _, field := range []string{"inverseRelations", "pageInfo { hasNextPage endCursor }", "labels { nodes { name } }"} {
			if !strings.Contains(req.query, field) {
				t.Fatalf("request %d query lacks %q:\n%s", i, field, req.query)
			}
		}
	}
	if reqs[0].variables["after"] != nil {
		t.Fatalf("first page after = %v, want null", reqs[0].variables["after"])
	}
	if reqs[1].variables["after"] != "cursor-1" {
		t.Fatalf("second page after = %v, want cursor-1", reqs[1].variables["after"])
	}
}

func TestListEligibleProjectFilter(t *testing.T) {
	fake, srv := newFakeLinear(t, reply{file: "issues_page2.json"})
	opts := Options{Project: "a1b2c3", Label: "bot", EligibleStates: []string{"Todo", "Ready"}}
	tr := newTestTracker(srv, opts, nil)

	if _, err := tr.ListEligible(context.Background()); err != nil {
		t.Fatalf("ListEligible: %v", err)
	}
	want := jsonValue(t, map[string]any{
		"project": map[string]any{"slugId": map[string]any{"eq": "a1b2c3"}},
		"labels":  map[string]any{"some": map[string]any{"name": map[string]any{"eqIgnoreCase": "bot"}}},
		"state":   map[string]any{"name": map[string]any{"in": []string{"Todo", "Ready"}}},
	})
	if got := fake.requests()[0].variables["filter"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("filter = %#v, want %#v", got, want)
	}
}

func TestGetByIdentifiersReportsBlockers(t *testing.T) {
	fake, srv := newFakeLinear(t, reply{file: "issues_get.json"})
	tr := newTestTracker(srv, teamOptions(), nil)

	issues, err := tr.Get(context.Background(), []string{"ENG-2", "ENG-10", "ENG-404"})
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got, want := keys(issues), []string{"ENG-2", "ENG-10"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("keys = %v, want %v", got, want)
	}
	if issues[0].State != tracker.IssueBlocked || !reflect.DeepEqual(issues[0].BlockedBy, []string{"ENG-9"}) {
		t.Fatalf("ENG-2 state %q blocked by %v, want blocked by [ENG-9]", issues[0].State, issues[0].BlockedBy)
	}
	if issues[1].State != tracker.IssueMerging {
		t.Fatalf("ENG-10 state = %q, want merging", issues[1].State)
	}
	want := jsonValue(t, map[string]any{"id": map[string]any{"in": []string{"ENG-2", "ENG-10", "ENG-404"}}})
	if got := fake.requests()[0].variables["filter"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("filter = %#v, want %#v", got, want)
	}
}

func TestGetNoKeysSendsNothing(t *testing.T) {
	fake, srv := newFakeLinear(t)
	issues, err := newTestTracker(srv, teamOptions(), nil).Get(context.Background(), nil)
	if err != nil || issues != nil {
		t.Fatalf("Get(nil) = %v, %v; want nil, nil", issues, err)
	}
	if n := len(fake.requests()); n != 0 {
		t.Fatalf("requests = %d, want 0", n)
	}
}

func TestNormalizeState(t *testing.T) {
	overrides := map[string]string{"merging": "Ready to Ship", "in_review": "Code Review"}
	cases := []struct {
		name, stateType string
		want            tracker.IssueState
	}{
		{"Todo", "unstarted", tracker.IssueTodo},
		{"In Progress", "started", tracker.IssueInProgress},
		{"In Review", "started", tracker.IssueInReview},
		{"Merging", "started", tracker.IssueMerging},
		{"Rework", "started", tracker.IssueRework},
		{"Done", "completed", tracker.IssueDone},
		{"Canceled", "canceled", tracker.IssueCancelled},
		{"Cancelled", "canceled", tracker.IssueCancelled},
		{"Duplicate", "canceled", tracker.IssueCancelled},
		{" in progress ", "started", tracker.IssueInProgress},
		// Overrides win over names and types.
		{"ready to ship", "started", tracker.IssueMerging},
		{"Code Review", "started", tracker.IssueInReview},
		// Unknown names fall back to the type.
		{"Ready", "unstarted", tracker.IssueTodo},
		{"Building", "started", tracker.IssueInProgress},
		{"Shipped", "completed", tracker.IssueDone},
		{"Won't Do", "canceled", tracker.IssueCancelled},
		{"Backlog", "backlog", tracker.IssueOther},
		{"Triage", "triage", tracker.IssueOther},
		{"Mystery", "unknown", tracker.IssueOther},
	}
	for _, tc := range cases {
		if got := normalizeState(tc.name, tc.stateType, overrides); got != tc.want {
			t.Errorf("normalizeState(%q, %q) = %q, want %q", tc.name, tc.stateType, got, tc.want)
		}
	}
}

func TestNormalizeStateDuplicateOverridesAreDeterministic(t *testing.T) {
	// Config drops duplicates; a caller that passes them still gets the
	// first normalized key in sorted order, every time.
	overrides := map[string]string{"rework": "Review", "in_review": "review", "merging": "REVIEW"}
	for range 50 {
		if got := normalizeState("Review", "started", overrides); got != tracker.IssueInReview {
			t.Fatalf("normalizeState = %q, want in_review", got)
		}
	}
}

func TestRateLimitedRetryAfter(t *testing.T) {
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	fake, srv := newFakeLinear(t,
		reply{status: http.StatusTooManyRequests, headers: map[string]string{"Retry-After": "90"}},
		reply{file: "issues_page2.json"},
	)
	tr := newTestTracker(srv, teamOptions(), clock)

	_, err := tr.ListEligible(context.Background())
	var limited tracker.ErrRateLimited
	if !errors.As(err, &limited) {
		t.Fatalf("err = %v, want ErrRateLimited", err)
	}
	if want := now.Add(90 * time.Second); !limited.RetryAt.Equal(want) {
		t.Fatalf("RetryAt = %s, want %s", limited.RetryAt, want)
	}

	// Inside the window the client sends nothing.
	now = now.Add(89 * time.Second)
	if _, err := tr.ListEligible(context.Background()); !errors.As(err, &limited) {
		t.Fatalf("err inside window = %v, want ErrRateLimited", err)
	}
	if n := len(fake.requests()); n != 1 {
		t.Fatalf("requests inside window = %d, want 1", n)
	}

	now = now.Add(time.Second)
	if _, err := tr.ListEligible(context.Background()); err != nil {
		t.Fatalf("ListEligible after window: %v", err)
	}
}

func TestRateLimitedErrorCodeUsesResetHeader(t *testing.T) {
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	reset := now.Add(42 * time.Minute)
	_, srv := newFakeLinear(t, reply{
		status:  http.StatusBadRequest,
		headers: map[string]string{"X-RateLimit-Requests-Reset": jsonNumber(reset.UnixMilli())},
		file:    "error_ratelimited.json",
	})
	tr := newTestTracker(srv, teamOptions(), func() time.Time { return now })

	_, err := tr.ListEligible(context.Background())
	var limited tracker.ErrRateLimited
	if !errors.As(err, &limited) || !limited.RetryAt.Equal(reset) {
		t.Fatalf("err = %v, want ErrRateLimited until %s", err, reset)
	}
}

func jsonNumber(n int64) string {
	data, _ := json.Marshal(n)
	return string(data)
}

func TestUnauthorized(t *testing.T) {
	for name, r := range map[string]reply{
		"http 401":             {status: http.StatusUnauthorized},
		"AUTHENTICATION_ERROR": {status: http.StatusBadRequest, file: "error_authentication.json"},
	} {
		t.Run(name, func(t *testing.T) {
			_, srv := newFakeLinear(t, r)
			_, err := newTestTracker(srv, teamOptions(), nil).ListEligible(context.Background())
			if !errors.Is(err, tracker.ErrUnauthorized) {
				t.Fatalf("err = %v, want ErrUnauthorized", err)
			}
			if !strings.Contains(err.Error(), "linear.app/settings/api") || !strings.Contains(err.Error(), "LINEAR_API_KEY") {
				t.Fatalf("err = %q, want the API key hint", err)
			}
		})
	}
}

func TestServerErrorsBackOffExponentially(t *testing.T) {
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	replies := make([]reply, 0, 7)
	for range 6 {
		replies = append(replies, reply{status: http.StatusBadGateway})
	}
	replies = append(replies, reply{file: "issues_page2.json"}, reply{status: http.StatusServiceUnavailable})
	fake, srv := newFakeLinear(t, replies...)
	tr := newTestTracker(srv, teamOptions(), func() time.Time { return now })

	for i, want := range []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 5 * time.Minute, 5 * time.Minute} {
		_, err := tr.ListEligible(context.Background())
		var unavailable *UnavailableError
		if !errors.As(err, &unavailable) {
			t.Fatalf("failure %d: err = %v, want UnavailableError", i+1, err)
		}
		if got := unavailable.RetryAt.Sub(now); got != want {
			t.Fatalf("failure %d: backoff = %s, want %s", i+1, got, want)
		}
		// Retrying early returns the same error without a request.
		sent := len(fake.requests())
		if _, err := tr.ListEligible(context.Background()); !errors.As(err, &unavailable) || len(fake.requests()) != sent {
			t.Fatalf("failure %d: early retry err = %v, sent %d more", i+1, err, len(fake.requests())-sent)
		}
		now = unavailable.RetryAt
	}

	if _, err := tr.ListEligible(context.Background()); err != nil {
		t.Fatalf("ListEligible after backoff: %v", err)
	}
	// A success resets the backoff to 30s.
	_, err := tr.ListEligible(context.Background())
	var unavailable *UnavailableError
	if !errors.As(err, &unavailable) || unavailable.RetryAt.Sub(now) != 30*time.Second {
		t.Fatalf("err after success = %v, want a 30s backoff", err)
	}
}

func TestNetworkErrorBacksOff(t *testing.T) {
	_, srv := newFakeLinear(t)
	srv.Close()
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	tr := newTestTracker(srv, teamOptions(), func() time.Time { return now })

	_, err := tr.ListEligible(context.Background())
	var unavailable *UnavailableError
	if !errors.As(err, &unavailable) || unavailable.RetryAt.Sub(now) != 30*time.Second {
		t.Fatalf("err = %v, want a 30s UnavailableError", err)
	}
}

func TestMissingApprovalStates(t *testing.T) {
	cases := []struct {
		name   string
		states map[string]string
		want   []tracker.IssueState
	}{
		{"default names", nil, []tracker.IssueState{tracker.IssueRework}},
		{"override found", map[string]string{"rework": "in review"}, nil},
		{"override missing", map[string]string{"merging": "Ship It"}, []tracker.IssueState{tracker.IssueMerging, tracker.IssueRework}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake, srv := newFakeLinear(t, reply{file: "workflow_states_no_rework.json"})
			opts := teamOptions()
			opts.States = tc.states
			missing, err := newTestTracker(srv, opts, nil).MissingApprovalStates(context.Background())
			if err != nil {
				t.Fatalf("MissingApprovalStates: %v", err)
			}
			if !reflect.DeepEqual(missing, tc.want) {
				t.Fatalf("missing = %v, want %v", missing, tc.want)
			}
			req := fake.requests()[0]
			wantFilter := jsonValue(t, map[string]any{"team": map[string]any{"key": map[string]any{"eq": "ENG"}}})
			if !strings.Contains(req.query, "workflowStates(") || !reflect.DeepEqual(req.variables["filter"], wantFilter) {
				t.Fatalf("request = %#v, want workflowStates filtered by team ENG", req)
			}
		})
	}
}

func TestTransitionIsNoOpWithoutRequests(t *testing.T) {
	fake, srv := newFakeLinear(t)
	var logs bytes.Buffer
	opts := teamOptions()
	opts.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	tr := newTestTracker(srv, opts, nil)

	for _, key := range []string{"ENG-4", "schedule"} {
		if err := tr.Transition(context.Background(), tracker.Ref{Key: key}, tracker.IssueDone); err != nil {
			t.Fatalf("Transition(%s): %v", key, err)
		}
	}
	if n := len(fake.requests()); n != 0 {
		t.Fatalf("requests = %d, want 0", n)
	}
	if want := "skipping transition of ENG-4 to done"; !strings.Contains(logs.String(), want) {
		t.Fatalf("logs = %q, want %q", logs.String(), want)
	}
}

func TestWritesOtherThanTransitionAreUnsupported(t *testing.T) {
	fake, srv := newFakeLinear(t)
	tr := newTestTracker(srv, teamOptions(), nil)
	ref := tracker.Ref{Key: "ENG-4"}
	if err := tr.UpsertWorkpad(context.Background(), ref, "pad"); !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("UpsertWorkpad err = %v, want ErrUnsupported", err)
	}
	if err := tr.AttachLink(context.Background(), ref, "https://example.com", "PR"); !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("AttachLink err = %v, want ErrUnsupported", err)
	}
	if n := len(fake.requests()); n != 0 {
		t.Fatalf("requests = %d, want 0", n)
	}
}
