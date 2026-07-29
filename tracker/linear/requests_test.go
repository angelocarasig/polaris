package linear

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/tracker"
)

// routedLinear answers each request by its operation name, keeps one
// workpad comment per issue the way Linear would, and counts requests per
// operation, so tests can measure what each tracker call costs.
type routedLinear struct {
	t  *testing.T
	mu sync.Mutex
	// workpad is the stored workpad comment's ID and body; empty ID means
	// the issue has none.
	workpadID, workpadBody string
	ops                    []string
	variables              []map[string]any
	queries                []string
}

var operationName = regexp.MustCompile(`^\s*(?:query|mutation)\s+(\w+)`)

func newRoutedLinear(t *testing.T) (*routedLinear, *httptest.Server) {
	t.Helper()
	fake := &routedLinear{t: t}
	srv := httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(srv.Close)
	return fake, srv
}

func (f *routedLinear) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var body struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		f.t.Errorf("decode request: %v", err)
	}
	match := operationName.FindStringSubmatch(body.Query)
	if match == nil {
		f.t.Errorf("request has no operation name: %s", body.Query)
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	op := match[1]
	f.ops = append(f.ops, op)
	f.variables = append(f.variables, body.Variables)
	f.queries = append(f.queries, body.Query)
	w.Header().Set("Content-Type", "application/json")

	input, _ := body.Variables["input"].(map[string]any)
	switch op {
	case "PolarisIssues":
		f.file(w, "issues_get.json")
	case "PolarisIssueState":
		f.file(w, "issue_state_todo.json")
	case "PolarisWorkflowStates":
		f.file(w, "workflow_states_team.json")
	case "PolarisOrganization":
		f.file(w, "organization_acme.json")
	case "PolarisIssueUpdate":
		f.file(w, "issue_update_ok.json")
	case "PolarisAttachmentCreate":
		f.file(w, "attachment_create_ok.json")
	case "PolarisWorkpad":
		nodes := []map[string]string{}
		if f.workpadID != "" {
			nodes = append(nodes, map[string]string{"id": f.workpadID, "body": f.workpadBody})
		}
		f.json(w, map[string]any{"data": map[string]any{"issue": map[string]any{
			"id": "uuid-eng-4", "comments": map[string]any{"nodes": nodes},
		}}})
	case "PolarisCommentUpdate":
		if body.Variables["id"] != f.workpadID || f.workpadID == "" {
			f.file(w, "error_comment_not_found.json")
			return
		}
		f.workpadBody, _ = input["body"].(string)
		f.file(w, "comment_update_ok.json")
	case "PolarisCommentCreate":
		f.workpadID = "comment-" + time.Now().Format("150405.000000000")
		f.workpadBody, _ = input["body"].(string)
		f.json(w, map[string]any{"data": map[string]any{"commentCreate": map[string]any{
			"success": true, "comment": map[string]any{"id": f.workpadID},
		}}})
	default:
		f.t.Errorf("unexpected operation %s", op)
		w.WriteHeader(http.StatusBadRequest)
	}
}

func (f *routedLinear) file(w http.ResponseWriter, name string) {
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		f.t.Errorf("read fixture: %v", err)
	}
	_, _ = w.Write(data)
}

func (f *routedLinear) json(w http.ResponseWriter, v any) {
	if err := json.NewEncoder(w).Encode(v); err != nil {
		f.t.Errorf("encode reply: %v", err)
	}
}

// deleteWorkpad removes the comment, as a person deleting it in Linear would.
func (f *routedLinear) deleteWorkpad() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.workpadID, f.workpadBody = "", ""
}

func (f *routedLinear) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.ops)
}

func (f *routedLinear) since(n int) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.ops[n:]...)
}

func (f *routedLinear) lastVariables() map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.variables[len(f.variables)-1]
}

// TestRequestsPerOperation measures the Linear requests each tracker call
// sends, the budget gate 54 overran: Linear allows 2,500 requests an hour
// per key, and the loop runs a cycle (a ListEligible) every second.
func TestRequestsPerOperation(t *testing.T) {
	fake, srv := newRoutedLinear(t)
	clock := &testClock{now: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)}
	opts := teamOptions()
	opts.ListInterval = 15 * time.Second
	tr := newTestTracker(srv, opts, clock.Now)
	ctx := context.Background()

	measure := func(name string, want int, call func() error) {
		t.Helper()
		before := fake.count()
		if err := call(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got := fake.since(before)
		t.Logf("%-34s %d request(s) %v", name, len(got), got)
		if len(got) != want {
			t.Errorf("%s sent %d requests %v, want %d", name, len(got), got, want)
		}
	}
	listEligible := func() error { _, err := tr.ListEligible(ctx); return err }
	pad := func(body string) func() error {
		return func() error { return tr.UpsertWorkpad(ctx, testRef, tracker.WorkpadMarker+"\n"+body) }
	}

	measure("ListEligible", 1, listEligible)
	clock.Advance(time.Second)
	measure("ListEligible again, 1s later", 0, listEligible)
	clock.Advance(15 * time.Second)
	measure("ListEligible after the interval", 1, listEligible)

	measure("Get (poll of 2 issues)", 1, func() error { _, err := tr.Get(ctx, []string{"ENG-2", "ENG-10"}); return err })
	if got := fake.lastVariables()["first"]; got != float64(2) {
		t.Errorf("Get of 2 issues asked for first: %v, want 2", got)
	}

	measure("Transition (first for the team)", 3, func() error { return tr.Transition(ctx, testRef, tracker.IssueDone) })
	measure("Transition", 2, func() error { return tr.Transition(ctx, testRef, tracker.IssueInProgress) })
	clock.Advance(time.Second)
	measure("ListEligible after a Transition", 1, listEligible)

	measure("UpsertWorkpad (no comment yet)", 2, pad("round 1"))
	measure("UpsertWorkpad (unchanged)", 0, pad("round 1"))
	measure("UpsertWorkpad (changed)", 1, pad("round 2"))
	fake.deleteWorkpad()
	measure("UpsertWorkpad (comment deleted)", 3, pad("round 3"))
	measure("UpsertWorkpad (changed again)", 1, pad("round 4"))

	measure("AttachLink", 1, func() error {
		return tr.AttachLink(ctx, testRef, "https://github.com/acme/app/pull/7", "PR #7")
	})

	measure("PrepareBoardURL", 1, func() error { return tr.PrepareBoardURL(ctx) })
	measure("PrepareBoardURL again", 0, func() error { return tr.PrepareBoardURL(ctx) })
}

// TestIssueQueryComplexity checks the issue queries keep their nested
// connections small. Linear charges complexity points per object, with each
// connection multiplying its children by its page size (50 when unset), and
// limits the points a key may spend per hour as well as the requests.
func TestIssueQueryComplexity(t *testing.T) {
	for _, connection := range []string{"labels", "inverseRelations"} {
		re := regexp.MustCompile(connection + `\(first: (\d+)\)`)
		match := re.FindStringSubmatch(issueFields)
		if match == nil {
			t.Errorf("issueFields reads %s with no first:, so Linear charges for 50", connection)
			continue
		}
		if n, err := strconv.Atoi(match[1]); err != nil || n > 10 {
			t.Errorf("issueFields reads %s(first: %s), want at most 10", connection, match[1])
		}
	}
	if strings.Contains(issueFields, "comments") {
		t.Error("issueFields reads comments: a poll doesn't need them")
	}
}

type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}
