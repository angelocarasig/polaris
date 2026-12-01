package loop

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/angelocarasig/polaris/delivery"
	"github.com/angelocarasig/polaris/internal/commitmsg"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/worktree"
)

// TestAgentMergeMessageNamesTheChange names an agent's merge after the
// commits it brings, never the agent: ALE-1's PR listed "chore: merge
// student-wu3 work" and "merge pilot-1 work".
func TestAgentMergeMessageNamesTheChange(t *testing.T) {
	cases := []struct {
		subjects []string
		want     string
	}{
		{[]string{"refactor: split the reader into a view model and a renderer"}, "refactor: split the reader into a view model and a renderer"},
		{[]string{"test: map the filter sheet", "test: add the filter flow"}, "test: map the filter sheet, and 1 more"},
		{[]string{"feat: add the filter", "test: cover the filter", "docs: note it."}, "chore: add the filter, and 2 more"},
		{[]string{"Work in progress."}, "chore: work in progress"},
		{[]string{"refactor: " + strings.Repeat("move the page cache behind its own protocol ", 3)}, "refactor: move the page cache behind its own protocol move the page"},
		{[]string{"feat: " + strings.Repeat("word ", 30), "fix: x"}, "chore: word word word word word word word word word word, and 1 more"},
		{nil, "chore: merge changes"},
		{[]string{"   "}, "chore: merge changes"},
	}
	for _, tc := range cases {
		got := agentMergeMessage(tc.subjects)
		if got != tc.want {
			t.Errorf("agentMergeMessage(%q) = %q, want %q", tc.subjects, got, tc.want)
		}
		if err := commitmsg.Check(got); err != nil {
			t.Errorf("agentMergeMessage(%q): %v", tc.subjects, err)
		}
		for _, agent := range []string{"student", "pilot", "wu3"} {
			if strings.Contains(got, agent+"-") {
				t.Errorf("agentMergeMessage(%q) = %q names an agent", tc.subjects, got)
			}
		}
	}
}

func TestStageCommitMessageFollowsTheFormat(t *testing.T) {
	cases := []struct{ order, task, want string }{
		{"42", "execute", "chore: execute stage for 42"},
		{"ALE-12", "Verify-iOS", "chore: verify-ios stage for ale-12"},
		{"7", "", "chore: work stage for 7"},
	}
	for _, tc := range cases {
		got := stageCommitMessage(tc.order, tc.task)
		if got != tc.want {
			t.Errorf("stageCommitMessage(%q, %q) = %q, want %q", tc.order, tc.task, got, tc.want)
		}
		if err := commitmsg.Check(got); err != nil {
			t.Errorf("stageCommitMessage(%q, %q): %v", tc.order, tc.task, err)
		}
	}
	long := stageCommitMessage(strings.Repeat("order-", 20), "execute")
	if err := commitmsg.Check(long); err != nil {
		t.Errorf("long order ID: %v", err)
	}
}

func TestDraftPRBodyHasNoAIMentions(t *testing.T) {
	body := draftPRBody(reducer.OpenDraftPRPayload{
		OrderID: "42", Branch: "polaris/42-x", Title: "Fix login", TrackerKey: "#42",
		Workpad: delivery.Workpad{OrderID: "42", Stages: []delivery.WorkpadStage{{Name: "execute", Kind: "work", Status: "running"}}},
	})
	if found := commitmsg.Mentions(body); len(found) > 0 {
		t.Fatalf("draft body mentions %q:\n%s", found, body)
	}
	if title := prTitle("#42", "Fix login", "42"); len(commitmsg.Mentions(title)) > 0 {
		t.Fatalf("PR title %q mentions AI", title)
	}
}

// TestStageCompletionRemovesAttributionBeforeRecordingHead checks that the
// agent's commits lose their trailers and bodies when the stage ends, the
// head the reducer records is the rewritten one, and only messages changed.
func TestStageCompletionRemovesAttributionBeforeRecordingHead(t *testing.T) {
	dir := newGitOrderRepo(t)
	base := runGitTest(t, dir, "rev-parse", "main")
	runGitTest(t, dir, "update-ref", "refs/remotes/origin/main", base)
	app := &worktree.App{Root: dir, Quiet: true, IntegrationBranch: "main"}
	l, rt := newGitOrderLoop(t, dir, app)

	if err := l.Cycle(context.Background()); err != nil {
		t.Fatalf("dispatch cycle: %v", err)
	}
	wtPath := worktree.WorktreePath(dir, "42")
	if err := os.WriteFile(filepath.Join(wtPath, "order.txt"), []byte("order\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, wtPath, "add", "order.txt")
	runGitTest(t, wtPath, "commit", "-q", "-m", "feat: add order file",
		"-m", "Explains the change.",
		"-m", "🤖 Generated with [Claude Code](https://claude.com/claude-code)\n\nCo-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>")
	agentHead := runGitTest(t, wtPath, "rev-parse", "HEAD")
	// Left uncommitted: Polaris commits it with its own message.
	if err := os.WriteFile(filepath.Join(wtPath, "left.txt"), []byte("left\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	rt.sessions[0].complete("completed")
	if err := l.Cycle(context.Background()); err != nil {
		t.Fatalf("completion cycle: %v", err)
	}

	head := runGitTest(t, wtPath, "rev-parse", "HEAD")
	if got := l.canonical.Orders["42"].Delivery.HeadSHA; got != head {
		t.Fatalf("recorded head = %s, want the rewritten branch head %s", got, head)
	}
	log := runGitTest(t, wtPath, "log", "--format=%B%x1e", base+"..HEAD")
	var msgs []string
	for _, m := range strings.Split(log, "\x1e") {
		if m = strings.TrimSpace(m); m != "" {
			msgs = append(msgs, m)
		}
	}
	want := []string{"chore: review stage for 42", "feat: add order file"}
	if strings.Join(msgs, "|") != strings.Join(want, "|") {
		t.Fatalf("messages = %q, want %q", msgs, want)
	}
	rewritten := runGitTest(t, wtPath, "rev-parse", "HEAD^")
	if rewritten == agentHead {
		t.Fatal("the agent's commit kept its SHA; its trailers were not removed")
	}
	if diff := runGitTest(t, wtPath, "diff", agentHead, rewritten); diff != "" {
		t.Fatalf("git diff old new = %q, want empty", diff)
	}
}

// TestStageCompletionLeavesOtherBranchAlone checks that when the order
// worktree has another branch checked out than the order's, nothing is
// rewritten and nothing is reported, and the stage still completes.
func TestStageCompletionLeavesOtherBranchAlone(t *testing.T) {
	dir := newGitOrderRepo(t)
	base := runGitTest(t, dir, "rev-parse", "main")
	app := &worktree.App{Root: dir, Quiet: true, IntegrationBranch: "main"}
	l, rt := newGitOrderLoop(t, dir, app)

	if err := l.Cycle(context.Background()); err != nil {
		t.Fatalf("dispatch cycle: %v", err)
	}
	orderBranch := l.canonical.Orders["42"].Delivery.Branch
	wtPath := worktree.WorktreePath(dir, "42")
	runGitTest(t, wtPath, "checkout", "-q", "-b", "elsewhere")
	if err := os.WriteFile(filepath.Join(wtPath, "x.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, wtPath, "add", "x.txt")
	runGitTest(t, wtPath, "commit", "-q", "-m", "feat: notes on claude",
		"-m", "Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>")
	other := runGitTest(t, wtPath, "rev-parse", "HEAD")

	rt.sessions[0].complete("completed")
	if err := l.Cycle(context.Background()); err != nil {
		t.Fatalf("completion cycle: %v", err)
	}

	if got := runGitTest(t, wtPath, "rev-parse", "elsewhere"); got != other {
		t.Fatalf("branch elsewhere moved from %s to %s", other, got)
	}
	if msg := runGitTest(t, wtPath, "log", "-1", "--format=%B", other); !strings.Contains(msg, "Co-Authored-By") {
		t.Fatalf("the other branch's commit was rewritten: %q", msg)
	}
	if got := runGitTest(t, dir, "rev-parse", orderBranch); got != base {
		t.Fatalf("order branch %s moved to %s, want %s", orderBranch, got, base)
	}
	events, err := os.ReadFile(filepath.Join(l.runtimeDir, "loop-events.ndjson"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if strings.Contains(string(events), string(LoopEventCommitAIMention)) {
		t.Fatalf("a commit on another branch was reported:\n%s", events)
	}
}
