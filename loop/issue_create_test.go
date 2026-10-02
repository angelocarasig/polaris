package loop

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/tracker"
	localtracker "github.com/angelocarasig/polaris/tracker/local"
)

func newIssueCreateLoop(t *testing.T, tr tracker.Tracker) *Loop {
	t.Helper()
	l, _ := newEffectTestLoop(t)
	l.deps.Tracker = tr
	l.registerTrackerEffects()
	return l
}

func issueCreateStatus(t *testing.T, l *Loop, requestID string) IssueCreateStatus {
	t.Helper()
	for _, status := range l.issueCreateStatuses() {
		if status.RequestID == requestID {
			return status
		}
	}
	t.Fatalf("no issue create status for %s in %#v", requestID, l.issueCreateStatuses())
	return IssueCreateStatus{}
}

func TestControlIssueCreateFilesIssueOnce(t *testing.T) {
	ft := &fakeTracker{}
	l := newIssueCreateLoop(t, ft)

	line := `{"id":"web-1","action":"issue-create","title":"Add dark mode","description":"Follow the system.","labels":["ui"],"priority":2}`
	if ack := l.processControlLine(line); ack.Status != "ok" {
		t.Fatalf("ack = %+v, want ok", ack)
	}
	record := ledgerRecord(t, l, reducer.TrackerCreateEffectID("web-1"))
	if record.Status != reducer.EffectLedgerPending {
		t.Fatalf("record = %+v, want pending", record)
	}
	if got := issueCreateStatus(t, l, "web-1"); got.Status != IssueCreatePending || got.Title != "Add dark mode" {
		t.Fatalf("status = %+v, want pending", got)
	}

	pumpEffects(t, l, 1)

	want := IssueCreateStatus{RequestID: "web-1", Status: IssueCreateCreated, Key: "NEW-1", URL: "https://tracker.test/NEW-1", Title: "Add dark mode"}
	if got := issueCreateStatus(t, l, "web-1"); got != want {
		t.Fatalf("status = %+v, want %+v", got, want)
	}
	wantInput := tracker.CreateInput{RequestID: "web-1", Title: "Add dark mode", Description: "Follow the system.", Labels: []string{"ui"}, Priority: 2}
	if got := ft.createsSnapshot(); len(got) != 1 || !slicesEqualCreate(got[0], wantInput) {
		t.Fatalf("creates = %#v, want %#v", got, wantInput)
	}
	l.publishState()
	if got := l.State().IssueCreates; len(got) != 1 || got[0] != want {
		t.Fatalf("published issue creates = %#v, want %#v", got, want)
	}

	// The same request again plans nothing new and files nothing new.
	if err := l.controlIssueCreate(ControlCommand{ID: "web-1", Action: "issue-create", Title: "Add dark mode"}); err != nil {
		t.Fatalf("repeat: %v", err)
	}
	pumpEffects(t, l, 1)
	if n := len(ft.createsSnapshot()); n != 1 {
		t.Fatalf("creates = %d, want 1", n)
	}
}

// TestControlIssueCreateInBacklog files a cleanup issue, as the chronicler
// does, in the tracker's backlog.
func TestControlIssueCreateInBacklog(t *testing.T) {
	ft := &fakeTracker{}
	l := newIssueCreateLoop(t, ft)
	line := `{"id":"cleanup-1","action":"issue-create","title":"Remove asyncAfter delays","labels":["polaris"],"backlog":true}`
	if ack := l.processControlLine(line); ack.Status != "ok" {
		t.Fatalf("ack = %+v, want ok", ack)
	}
	pumpEffects(t, l, 1)
	if got := ft.createsSnapshot(); len(got) != 1 || !got[0].Backlog || got[0].Title != "Remove asyncAfter delays" {
		t.Fatalf("creates = %#v, want one in the backlog", got)
	}
}

func slicesEqualCreate(a, b tracker.CreateInput) bool {
	return a.RequestID == b.RequestID && a.Title == b.Title && a.Description == b.Description &&
		slices.Equal(a.Labels, b.Labels) && a.Priority == b.Priority
}

func TestControlIssueCreateRejectsInvalid(t *testing.T) {
	tests := map[string]string{
		"empty title":    `{"id":"web-1","action":"issue-create","title":"  "}`,
		"long title":     fmt.Sprintf(`{"id":"web-1","action":"issue-create","title":%q}`, strings.Repeat("x", tracker.MaxTitleLength+1)),
		"bad priority":   `{"id":"web-1","action":"issue-create","title":"t","priority":7}`,
		"bad request id": `{"id":"web/1","action":"issue-create","title":"t"}`,
	}
	for name, line := range tests {
		t.Run(name, func(t *testing.T) {
			l := newIssueCreateLoop(t, &fakeTracker{})
			if ack := l.processControlLine(line); ack.Status != "error" {
				t.Fatalf("ack = %+v, want error", ack)
			}
			if n := len(l.issueCreateStatuses()); n != 0 {
				t.Fatalf("issue creates = %d, want 0", n)
			}
		})
	}
}

func TestIssueCreateFailureStatuses(t *testing.T) {
	t.Run("rejected", func(t *testing.T) {
		ft := &fakeTracker{createErr: fmt.Errorf("%w: linear labels not found: Nope", tracker.ErrInvalidCreate)}
		l := newIssueCreateLoop(t, ft)
		if err := l.controlIssueCreate(ControlCommand{ID: "web-1", Title: "t", Labels: []string{"Nope"}}); err != nil {
			t.Fatal(err)
		}
		pumpEffects(t, l, 1)
		got := issueCreateStatus(t, l, "web-1")
		if got.Status != IssueCreateFailed || !strings.Contains(got.Error, "linear labels not found: Nope") {
			t.Fatalf("status = %+v, want failed naming the label", got)
		}
		if record := ledgerRecord(t, l, "create:web-1"); record.Status != reducer.EffectLedgerDone {
			t.Fatalf("record = %+v, want done (no retry)", record)
		}
	})
	t.Run("retrying", func(t *testing.T) {
		ft := &fakeTracker{createErr: errors.New("linear unavailable")}
		l := newIssueCreateLoop(t, ft)
		if err := l.controlIssueCreate(ControlCommand{ID: "web-2", Title: "t"}); err != nil {
			t.Fatal(err)
		}
		pumpEffects(t, l, 1)
		got := issueCreateStatus(t, l, "web-2")
		if got.Status != IssueCreatePending || got.Error != "linear unavailable" {
			t.Fatalf("status = %+v, want pending with the last error", got)
		}
	})
}

// TestIssueCreateLocalReachesBacklog files through the real local tracker:
// the item lands in todos.md and the next backlog read lists it.
func TestIssueCreateLocalReachesBacklog(t *testing.T) {
	l, _ := newEffectTestLoop(t)
	layout := paths.New(l.projectDir)
	if err := os.WriteFile(layout.Todos, []byte("# Todos\n\n<!-- next-id: 4 -->\n\n## Inbox\n\n3. [ ] Existing\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tr := localtracker.New(layout)
	l.deps.Tracker = tr
	l.registerTrackerEffects()

	line := `{"id":"web-9","action":"issue-create","title":"New from the dialog\n5. [x] injected","labels":["ui"]}`
	if ack := l.processControlLine(line); ack.Status != "ok" {
		t.Fatalf("ack = %+v", ack)
	}
	pumpEffects(t, l, 1)

	if got := issueCreateStatus(t, l, "web-9"); got.Status != IssueCreateCreated || got.Key != "4" {
		t.Fatalf("status = %+v, want created as 4", got)
	}
	data, err := os.ReadFile(layout.Todos)
	if err != nil {
		t.Fatal(err)
	}
	want := "# Todos\n\n<!-- next-id: 5 -->\n\n## Inbox\n\n3. [ ] Existing\n4. [ ] New from the dialog 5. [x] injected #ui\n   <!-- polaris:request web-9 -->\n"
	if string(data) != want {
		t.Fatalf("todos.md = %q, want %q", data, want)
	}
	eligible, err := tr.ListEligible(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if keys := issueKeys(eligible); !slices.Equal(keys, []string{"3", "4"}) {
		t.Fatalf("eligible = %v, want [3 4]", keys)
	}
}

func issueKeys(issues []tracker.Issue) []string {
	out := make([]string, 0, len(issues))
	for _, issue := range issues {
		out = append(out, issue.Key)
	}
	return out
}
