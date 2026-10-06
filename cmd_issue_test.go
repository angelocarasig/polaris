package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/internal/statever"
	"github.com/angelocarasig/polaris/loop"
)

func runIssueCmd(t *testing.T, args ...string) (string, error) {
	t.Helper()
	return runRootCmd(t, append([]string{"issue"}, args...)...)
}

func fastIssuePolls(t *testing.T) {
	t.Helper()
	old := issuePollInterval
	issuePollInterval = 10 * time.Millisecond
	t.Cleanup(func() { issuePollInterval = old })
}

// TestIssueCreateSendsABacklogCleanup asks the loop to file a cleanup
// issue in the tracker's backlog, as the chronicler does, with a request
// ID drawn from the order and the title, so asking twice files once.
func TestIssueCreateSendsABacklogCleanup(t *testing.T) {
	s := newAgentCLISession(t)
	t.Setenv("POLARIS_AGENT_ID", "chronicler-1")
	writeTestFile(t, filepath.Join(s.caller, "cleanup.md"), "Replace each asyncAfter with an awaited task.\n")
	f := startFakeLoop(t, s.runtimeDir, okAck(`{}`))
	args := []string{"create", "--title", "Remove asyncAfter delays", "--description-file", "cleanup.md", "--label", "polaris", "--backlog"}
	out, err := runIssueCmd(t, args...)
	if err != nil {
		t.Fatalf("issue create: %v\n%s", err, out)
	}
	first := f.only(t)
	want := loop.ControlCommand{ID: first.ID, At: first.At, Action: "issue-create", Title: "Remove asyncAfter delays",
		Description: "Replace each asyncAfter with an awaited task.", Labels: []string{"polaris"}, Backlog: true}
	if !reflectEqualJSON(first, want) || !strings.HasPrefix(first.ID, "issue-42-") {
		t.Fatalf("command = %+v, want %+v with an order-derived request ID", first, want)
	}
	if !strings.Contains(out, first.ID) {
		t.Fatalf("output = %q, want the request ID", out)
	}

	// Asked again, it sends the same request ID, so the loop files once.
	again, err := runIssueCmd(t, args...)
	if err != nil {
		t.Fatal(err)
	}
	if again != out {
		t.Fatalf("second output = %q, want %q with the same request ID", again, out)
	}
}

// writeIssueCreated writes canonical state whose ledger holds the done
// tracker_create effect for requestID.
func writeIssueCreated(t *testing.T, runtimeDir, requestID, result string) {
	t.Helper()
	ledger := reducer.NewEffectLedger()
	id := reducer.TrackerCreateEffectID(requestID)
	ledger.Record(reducer.Effect{EffectID: id, Type: reducer.EffectTrackerCreate, Payload: json.RawMessage(`{"request_id":"` + requestID + `","title":"t"}`)})
	if err := ledger.MarkRunning(id); err != nil {
		t.Fatal(err)
	}
	if err := ledger.MarkDone(id, reducer.EffectResult{EffectID: id, Status: reducer.EffectResultCompleted, Payload: json.RawMessage(result)}); err != nil {
		t.Fatal(err)
	}
	st := state.State{Orders: map[string]state.OrderNode{"42": {OrderID: "42", Status: state.OrderActive}}, Mode: state.RunModeAuto,
		SchemaVersion: statever.Current, LastEventID: "1"}
	if err := reducer.WriteSnapshotAtomic(filepath.Join(runtimeDir, "state.snapshot.json"), reducer.BuildSnapshot(st, ledger, time.Now())); err != nil {
		t.Fatal(err)
	}
}

// TestIssueCreateWaitsForTheKey prints the filed issue's key once the
// tracker has it, and the tracker's refusal when it refuses.
func TestIssueCreateWaitsForTheKey(t *testing.T) {
	fastIssuePolls(t)
	s := newAgentCLISession(t)
	startFakeLoop(t, s.runtimeDir, func(cmd loop.ControlCommand) loop.ControlAck {
		go func() {
			time.Sleep(30 * time.Millisecond)
			writeIssueCreated(t, s.runtimeDir, cmd.ID, `{"outcome":"created","key":"ENG-9","url":"https://linear.app/acme/issue/ENG-9"}`)
		}()
		return loop.ControlAck{Status: "ok"}
	})
	out, err := runIssueCmd(t, "create", "--title", "Remove asyncAfter delays", "--backlog", "--wait")
	if err != nil {
		t.Fatalf("issue create --wait: %v\n%s", err, out)
	}
	var got map[string]string
	if err := json.Unmarshal([]byte(out), &got); err != nil || got["key"] != "ENG-9" || got["url"] == "" {
		t.Fatalf("output = %q, want the filed key and URL", out)
	}

	s2 := newAgentCLISession(t)
	startFakeLoop(t, s2.runtimeDir, func(cmd loop.ControlCommand) loop.ControlAck {
		writeIssueCreated(t, s2.runtimeDir, cmd.ID, `{"outcome":"rejected","error":"new issue invalid: linear labels not found: cleanup"}`)
		return loop.ControlAck{Status: "ok"}
	})
	_, err = runIssueCmd(t, "create", "--title", "x", "--label", "cleanup", "--wait")
	if err == nil || !strings.Contains(err.Error(), "labels not found") {
		t.Fatalf("refused create: %v, want the tracker's reason", err)
	}
	// The refusal is stored under the request ID, so the same command
	// would only read it again: the error says how to retry.
	if !strings.Contains(err.Error(), "pass a new --request-id") {
		t.Fatalf("refused create: %v, want it to say to pass a new --request-id to retry", err)
	}
}

// TestIssueRequestIDCoversWhatIsFiled derives the request ID inside an
// order from everything the issue is filed with: the same request with
// other labels, or in or out of the backlog, is a new issue, not a repeat.
// Label order does not matter.
func TestIssueRequestIDCoversWhatIsFiled(t *testing.T) {
	t.Setenv("POLARIS_ORDER_ID", "42")
	id := func(labels []string, backlog bool) string {
		t.Helper()
		got, err := issueRequestID("Remove asyncAfter delays", "Replace each.", labels, backlog)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	base := id([]string{"polaris"}, true)
	if id([]string{"polaris"}, true) != base {
		t.Fatal("the same request gave two request IDs")
	}
	if id([]string{"cleanup", "polaris"}, true) != id([]string{"polaris", "cleanup"}, true) {
		t.Fatal("label order changed the request ID")
	}
	for name, other := range map[string]string{
		"another label": id([]string{"polaris", "cleanup"}, true),
		"no labels":     id(nil, true),
		"not backlog":   id([]string{"polaris"}, false),
	} {
		if other == base {
			t.Errorf("%s: request ID %s is the same as the original's", name, other)
		}
	}
}
