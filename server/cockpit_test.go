package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/angelocarasig/polaris/agent"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/internal/projection"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/loop"
)

// TestHandoverFilesAreServed serves an order's plan, log, and each of its
// agents' brief and report as markdown for the issue page, and nothing
// else: not another agent's folder, not any other file name.
func TestHandoverFilesAreServed(t *testing.T) {
	layout := paths.New(t.TempDir())
	files := map[string]string{
		agent.PlanPath(layout.State, "ALE-12"):              "# Plan\n",
		agent.LogPath(layout.State, "ALE-12"):               "- 09:00 started\n",
		agent.BriefPath(layout.State, "ALE-12", "tutor-1"):  "# Brief\n",
		agent.ReportPath(layout.State, "ALE-12", "tutor-1"): "# Report\n",
		agent.BriefPath(layout.State, "ALE-12", "stranger"): "# Not this order's agent\n",
	}
	for path, body := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, path, []byte(body))
	}
	s, err := New(Options{
		RuntimeDir: layout.State,
		LoopStateProvider: &staticProvider{state: loop.LoopState{Projection: projection.SnapshotView{
			Orders: []projection.OrderProjection{{ID: "ALE-12", Status: "active", Agents: []state.AgentNode{{ID: "tutor-1"}}}},
		}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for url, want := range map[string]string{
		"/api/orders/ALE-12/handover/plan":         "# Plan\n",
		"/api/orders/ALE-12/handover/log":          "- 09:00 started\n",
		"/api/orders/ALE-12/agents/tutor-1/brief":  "# Brief\n",
		"/api/orders/ALE-12/agents/tutor-1/report": "# Report\n",
	} {
		resp, body := serveProof(t, s, url, nil)
		if resp.StatusCode != http.StatusOK || string(body) != want {
			t.Fatalf("%s = %d %q, want %q", url, resp.StatusCode, body, want)
		}
		if ct := resp.Header.Get("Content-Type"); ct != "text/markdown; charset=utf-8" {
			t.Fatalf("%s content type = %q", url, ct)
		}
	}
	for _, url := range []string{
		"/api/orders/ALE-12/agents/stranger/brief",
		"/api/orders/ALE-12/handover/report",
		"/api/orders/ALE-12/agents/tutor-1/plan",
		"/api/orders/missing/handover/plan",
		"/api/orders/ALE-12/agents/..%2F..%2Fx/brief",
	} {
		if resp, body := serveProof(t, s, url, nil); resp.StatusCode != http.StatusNotFound {
			t.Fatalf("%s = %d %q, want 404", url, resp.StatusCode, body)
		}
	}
	if err := os.Remove(agent.LogPath(layout.State, "ALE-12")); err != nil {
		t.Fatal(err)
	}
	if resp, _ := serveProof(t, s, "/api/orders/ALE-12/handover/log", nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("a log not written yet = %d, want 404", resp.StatusCode)
	}
}

// TestHandoverFileSymlinkStaysInside serves a handover file only from
// inside the state folder: a plan.md or report.md that is a symlink to a
// file elsewhere is not found, one pointing inside is served.
func TestHandoverFileSymlinkStaysInside(t *testing.T) {
	layout := paths.New(t.TempDir())
	secret := filepath.Join(t.TempDir(), "secret.txt")
	writeTestFile(t, secret, []byte("api key\n"))
	plan := agent.PlanPath(layout.State, "ALE-12")
	report := agent.ReportPath(layout.State, "ALE-12", "tutor-1")
	brief := agent.BriefPath(layout.State, "ALE-12", "tutor-1")
	for _, dir := range []string{filepath.Dir(plan), filepath.Dir(report)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeTestFile(t, brief, []byte("# Brief\n"))
	if err := os.Symlink(secret, plan); err != nil {
		t.Fatal(err)
	}
	// Inside the folder, a link is relative: os.Root reads an absolute one
	// as leaving it, wherever it points.
	if err := os.Symlink(filepath.Base(brief), report); err != nil {
		t.Fatal(err)
	}
	s, err := New(Options{
		RuntimeDir: layout.State,
		LoopStateProvider: &staticProvider{state: loop.LoopState{Projection: projection.SnapshotView{
			Orders: []projection.OrderProjection{{ID: "ALE-12", Status: "active", Agents: []state.AgentNode{{ID: "tutor-1"}}}},
		}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp, body := serveProof(t, s, "/api/orders/ALE-12/handover/plan", nil); resp.StatusCode != http.StatusNotFound || strings.Contains(string(body), "api key") {
		t.Fatalf("plan.md linking outside = %d %q, want 404", resp.StatusCode, body)
	}
	if resp, body := serveProof(t, s, "/api/orders/ALE-12/agents/tutor-1/report", nil); resp.StatusCode != http.StatusOK || string(body) != "# Brief\n" {
		t.Fatalf("report.md linking inside = %d %q, want the brief", resp.StatusCode, body)
	}
}

// TestOrderHeadNeedsAnOrderCheckout answers no head for an order folder
// that is not a git checkout, rather than the repository around it.
func TestOrderHeadNeedsAnOrderCheckout(t *testing.T) {
	project := t.TempDir()
	gitRun(t, project, "init", "-q", "-b", "main")
	gitRun(t, project, "-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "--allow-empty", "-m", "project")
	layout := paths.New(project)
	if err := os.MkdirAll(filepath.Join(layout.Worktrees, loop.OrderWorktreeName("ALE-12")), 0o755); err != nil {
		t.Fatal(err)
	}
	s, err := New(Options{
		RuntimeDir: layout.State, WorktreesDir: layout.Worktrees,
		LoopStateProvider: &staticProvider{state: loop.LoopState{Projection: projection.SnapshotView{
			Orders: []projection.OrderProjection{{ID: "ALE-12", Status: "active", Delivery: &state.OrderDeliveryNode{Branch: "polaris/ale-12"}}},
		}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp, body := serveProof(t, s, "/api/orders/ALE-12/head", nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("head of a plain folder = %d %s, want 404", resp.StatusCode, body)
	}
}

// TestOrderHeadFollowsCommits answers the order branch's HEAD, cheaply, so
// the issue page fetches the live diff again only after a commit.
func TestOrderHeadFollowsCommits(t *testing.T) {
	layout := paths.New(t.TempDir())
	wt := filepath.Join(layout.Worktrees, loop.OrderWorktreeName("ALE-12"))
	if err := os.MkdirAll(wt, 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun(t, wt, "init", "-q", "-b", "polaris/ale-12")
	gitRun(t, wt, "-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "--allow-empty", "-m", "base")
	s, err := New(Options{
		RuntimeDir: layout.State, WorktreesDir: layout.Worktrees,
		LoopStateProvider: &staticProvider{state: loop.LoopState{Projection: projection.SnapshotView{
			Orders: []projection.OrderProjection{{ID: "ALE-12", Status: "active", Delivery: &state.OrderDeliveryNode{Branch: "polaris/ale-12"}}},
		}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	head := func() string {
		t.Helper()
		resp, body := serveProof(t, s, "/api/orders/ALE-12/head", nil)
		var got struct{ Head string }
		if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &got) != nil {
			t.Fatalf("head = %d %q", resp.StatusCode, body)
		}
		return got.Head
	}
	if got, want := head(), gitOut(t, wt, "rev-parse", "HEAD"); got != want {
		t.Fatalf("head = %q, want %q", got, want)
	}
	gitRun(t, wt, "-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "--allow-empty", "-m", "a writer's commit")
	if got, want := head(), gitOut(t, wt, "rev-parse", "HEAD"); got != want {
		t.Fatalf("head after a commit = %q, want %q", got, want)
	}
	if resp, _ := serveProof(t, s, "/api/orders/missing/head", nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown order head = %d, want 404", resp.StatusCode)
	}
}
