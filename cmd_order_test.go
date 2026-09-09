package main

import (
	"strings"
	"testing"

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
