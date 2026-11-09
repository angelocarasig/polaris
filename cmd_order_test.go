package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/internal/timeline"
	"github.com/angelocarasig/polaris/loop"
)

// TestOrderReadySendsTheOrder asks the loop to finish the calling driver's
// order, or the one --order names.
func TestOrderReadySendsTheOrder(t *testing.T) {
	for _, tt := range []struct {
		args []string
		want string
	}{
		{nil, "42"},
		{[]string{"--order", "43"}, "43"},
	} {
		s := newAgentCLISession(t)
		f := startFakeLoop(t, s.runtimeDir, okAck(`{}`))
		if out, err := runRootCmd(t, append([]string{"order", "ready"}, tt.args...)...); err != nil {
			t.Fatalf("order ready %v: %v\n%s", tt.args, err, out)
		}
		if cmd := f.only(t); cmd.Action != "order-ready" || cmd.OrderID != tt.want {
			t.Fatalf("command = %+v, want order-ready for %s", cmd, tt.want)
		}
	}
}

func TestOrderReadyReturnsTheLoopsRefusal(t *testing.T) {
	s := newAgentCLISession(t)
	startFakeLoop(t, s.runtimeDir, func(loop.ControlCommand) loop.ControlAck {
		return loop.ControlAck{Status: "error", Message: `order "42" has no running drive stage to finish`}
	})
	if _, err := runRootCmd(t, "order", "ready"); err == nil || !strings.Contains(err.Error(), "no running drive stage") {
		t.Fatalf("err = %v, want the loop's refusal", err)
	}
}

// TestOrderTimelineReadsTheCallersOrder prints the timeline of the calling
// session's order from the runtime directory alone, no loop running, as
// markdown or JSON.
func TestOrderTimelineReadsTheCallersOrder(t *testing.T) {
	s := newAgentCLISession(t)
	writeAgentState(t, s.runtimeDir, state.AgentNode{ID: "student-1", Role: "student", Model: "claude-haiku-5-5", Status: state.AgentQueued})
	out, err := runRootCmd(t, "order", "timeline")
	if err != nil || !strings.Contains(out, "# Timeline of 42") || !strings.Contains(out, "| student-1 | student |") {
		t.Fatalf("timeline = %q, %v", out, err)
	}
	out, err = runRootCmd(t, "order", "timeline", "--json")
	var tl timeline.Timeline
	if err != nil || json.Unmarshal([]byte(out), &tl) != nil || tl.OrderID != "42" || len(tl.Agents) != 1 {
		t.Fatalf("timeline --json = %q, %v", out, err)
	}
	if _, err := runRootCmd(t, "order", "timeline", "--order", "43"); err == nil || !strings.Contains(err.Error(), "43") {
		t.Fatalf("unknown order: %v", err)
	}
}
