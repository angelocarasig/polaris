package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/internal/projection"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/loop"
	"github.com/angelocarasig/polaris/worktree"
)

func postControl(t *testing.T, s *Server, body string) *http.Response {
	t.Helper()
	req := httptest.NewRequest("POST", "/api/control", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.httpServer.Handler.ServeHTTP(w, req)
	return w.Result()
}

// The loop handles park-review and add-stage, so the API must pass them
// through, along with the review actions. The old per-stage review actions
// are gone.
func TestPostControlReviewActions(t *testing.T) {
	s, dir := testServer(t)
	accepted := []string{
		`{"action":"review-approve","order_id":"o-1","value":"2"}`,
		`{"action":"review-rework","order_id":"o-1","prompt":"Rename the flag"}`,
		`{"action":"review-close","order_id":"o-1"}`,
		`{"action":"retry-publish","order_id":"o-1"}`,
		`{"action":"park-review","order_id":"o-1","prompt":"needs a human"}`,
		`{"action":"add-stage","order_id":"o-1","task_key":"quality"}`,
	}
	for _, body := range accepted {
		if resp := postControl(t, s, body); resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: status = %d, want 200", body, resp.StatusCode)
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, "control.ndjson"))
	if err != nil {
		t.Fatalf("read control.ndjson: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != len(accepted) {
		t.Fatalf("queued %d commands, want %d", len(lines), len(accepted))
	}
	var rework loop.ControlCommand
	if err := json.Unmarshal([]byte(lines[1]), &rework); err != nil {
		t.Fatalf("parse rework: %v", err)
	}
	if rework.Prompt != "Rename the flag" || rework.OrderID != "o-1" {
		t.Fatalf("rework command = %+v", rework)
	}

	for _, action := range []string{"merge", "reject", "request-changes"} {
		resp := postControl(t, s, `{"action":"`+action+`","order_id":"o-1"}`)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400", action, resp.StatusCode)
		}
	}
}

func gitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return strings.TrimSpace(string(out))
}

// The diff endpoint reads the order's own worktree, found from canonical
// delivery state, and diffs from the delivery's BaseSHA rather than local
// main.
func TestReviewDiffReadsOrderWorktree(t *testing.T) {
	layout := paths.New(t.TempDir())
	wt := filepath.Join(layout.Worktrees, loop.OrderWorktreeName("ENG-1"))
	if err := os.MkdirAll(wt, 0o755); err != nil {
		t.Fatal(err)
	}
	commit := func(name, content, msg string) {
		t.Helper()
		writeTestFile(t, filepath.Join(wt, name), []byte(content))
		gitRun(t, wt, "add", name)
		gitRun(t, wt, "-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "-m", msg)
	}
	gitRun(t, wt, "init", "-q", "-b", "main")
	gitRun(t, wt, "-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "--allow-empty", "-m", "base")
	gitRun(t, wt, "checkout", "-q", "-b", "polaris/eng-1")
	// The branch was rebased onto a main commit local main never saw: the
	// diff must start there, not at local main.
	commit("merged.go", "package merged\n", "merged on GitHub")
	baseSHA := gitOut(t, wt, "rev-parse", "HEAD")
	commit("login.go", "package login\n", "add login")

	delivery := &state.OrderDeliveryNode{Branch: "polaris/eng-1", BaseSHA: baseSHA}
	s, err := New(Options{
		RuntimeDir:   layout.State,
		WorktreesDir: layout.Worktrees,
		LoopStateProvider: &staticProvider{state: loop.LoopState{Projection: projection.SnapshotView{
			Orders: []projection.OrderProjection{
				{ID: "ENG-1", Status: "in_review", Delivery: delivery},
				{ID: "plain", Status: "active"},
			},
		}}},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	resp, body := serveProof(t, s, "/api/reviews/ENG-1/diff", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d (body %q), want 200", resp.StatusCode, body)
	}
	var diff worktree.DiffResult
	if err := json.Unmarshal(body, &diff); err != nil {
		t.Fatalf("decode diff: %v", err)
	}
	if !strings.Contains(diff.Diff, "login.go") {
		t.Fatalf("diff = %+v, want the order's change", diff)
	}
	if strings.Contains(diff.Diff, "merged.go") {
		t.Fatalf("diff = %+v, want nothing from before the delivery base", diff)
	}

	// A base SHA that is not hex never reaches git.
	delivery.BaseSHA = "--output=/tmp/x"
	resp, body = serveProof(t, s, "/api/reviews/ENG-1/diff", nil)
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("bad base: status = %d (body %q), want 500", resp.StatusCode, body)
	}
	assertFailureStateMessage(t, string(body))
	delivery.BaseSHA = baseSHA

	for _, id := range []string{"plain", "missing"} {
		resp, body := serveProof(t, s, "/api/reviews/"+id+"/diff", nil)
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("%s: status = %d, want 404", id, resp.StatusCode)
		}
		assertFailureStateMessage(t, string(body))
	}

	// A server without the layout's worktrees directory serves no diffs.
	s.worktreesDir = ""
	resp, body = serveProof(t, s, "/api/reviews/ENG-1/diff", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("no worktrees dir: status = %d, want 404", resp.StatusCode)
	}
	assertFailureStateMessage(t, string(body))
}
