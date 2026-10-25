package loop

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/event"
	"github.com/angelocarasig/polaris/github"
	"github.com/angelocarasig/polaris/internal/orderx"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/mise"
	loopruntime "github.com/angelocarasig/polaris/runtime"
)

// promotionLoop is a loop holding orders, with the scheduler's proposal
// in orders-next.json, ready for prepareOrdersForCycle to promote it.
func promotionLoop(t *testing.T, orders map[string]state.OrderNode, proposed ...orderx.CompactOrder) *Loop {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	if err := writeOrdersAtomic(ordersPath, OrdersFile{}); err != nil {
		t.Fatal(err)
	}
	writeCompactOrders(t, filepath.Join(runtimeDir, "orders-next.json"), orderx.CompactOrdersFile{Orders: proposed})
	l := &Loop{
		projectDir: projectDir,
		runtimeDir: runtimeDir,
		config:     config.DefaultConfig(),
		registry:   testLoopRegistry(),
		logger:     slog.New(slog.DiscardHandler),
		events:     event.NewLoopEventWriter(filepath.Join(runtimeDir, "loop-events.ndjson")),
		deps: Dependencies{
			Runtimes:       map[string]loopruntime.Runtime{"process": newMockRuntime()},
			Worktree:       &fakeWorktree{},
			Tracker:        &fakeTracker{},
			Mise:           &fakeMise{},
			Monitor:        fakeMonitor{},
			Now:            time.Now,
			OrdersFile:     ordersPath,
			OrdersNextFile: filepath.Join(runtimeDir, "orders-next.json"),
			StatusFile:     filepath.Join(runtimeDir, "status.json"),
		},
		state:     StateRunning,
		cooks:     cookTracker{activeCooksByOrder: map[string]*cookHandle{}, adoptedTargets: map[string]string{}},
		cmds:      cmdProcessor{processedIDs: map[string]struct{}{}},
		canonical: state.State{Orders: orders},
	}
	l.canonicalLoaded = true
	return l
}

// deliveredOrder is a terminal order with branch polaris/<id> and PR pr.
func deliveredOrder(id string, status state.OrderLifecycleStatus, pr int) state.OrderNode {
	return state.OrderNode{
		OrderID: id, Sequence: 1, Title: "old", Status: status,
		Stages: []state.StageNode{{StageIndex: 0, TaskKey: "execute", Skill: "execute", Status: state.StageFailed}},
		Delivery: &state.OrderDeliveryNode{
			Branch: "polaris/" + id, PRNumber: pr, HeadSHA: "head",
			Tracker: state.TrackerRef{Provider: "local", Key: id},
		},
	}
}

func proposal(id string) orderx.CompactOrder {
	return orderx.CompactOrder{ID: id, Title: "again", Stages: []orderx.CompactStage{{Do: "execute", With: "claude", Model: "opus"}}}
}

// TestPromotionRequeuesAFailedDeliveredOrder: the audit fails a delivered
// order whose skills went, and the scheduler may propose its issue again.
// Promotion requeues it on its branch and PR #7, with the proposal's
// stages, instead of replacing it with a fresh order that has neither.
func TestPromotionRequeuesAFailedDeliveredOrder(t *testing.T) {
	failed := deliveredOrder("ALE-10", state.OrderFailed, 7)
	failed.Stages[0].Attempts = []state.AttemptNode{{AttemptID: "a0", SessionID: "s0", Status: state.AttemptFailed}}
	l := promotionLoop(t, map[string]state.OrderNode{"ALE-10": failed}, proposal("ALE-10"))
	l.deps.GitHub = prOnGitHub(7, github.PRStatusOpen)

	if _, _, err := l.prepareOrdersForCycle(mise.Brief{}, false); err != nil {
		t.Fatalf("prepareOrdersForCycle: %v", err)
	}
	order := l.canonical.Orders["ALE-10"]
	if order.Status != state.OrderPending || order.Title != "again" {
		t.Fatalf("order = %+v, want it requeued with the proposal", order)
	}
	if !reflect.DeepEqual(order.Delivery, failed.Delivery) {
		t.Fatalf("delivery = %+v, want branch polaris/ALE-10 and PR #7 kept: %+v", order.Delivery, failed.Delivery)
	}
	if len(order.Stages) != 1 || order.Stages[0].TaskKey != "execute" || order.Stages[0].Status != state.StagePending || len(order.Stages[0].Attempts) != 0 {
		t.Fatalf("stages = %+v, want the proposal's one execute stage, pending, with no attempts", order.Stages)
	}
}

// prOnGitHub is a fake GitHub holding PR number in status.
func prOnGitHub(number int, status github.PRStatus) *fakeGitHub {
	gh := newFakeGitHub()
	gh.prs[number] = &github.PRState{Number: number, State: status}
	return gh
}

// TestPromotionFollowsAFailedOrdersPR reads the failed order's PR on
// GitHub before requeueing it for a proposal: merged is refused loudly,
// as a completed order is, leaving the order as it is; closed replaces
// it fresh, as a cancelled order is, so its next run opens a new PR.
func TestPromotionFollowsAFailedOrdersPR(t *testing.T) {
	t.Run("merged", func(t *testing.T) {
		failed := deliveredOrder("ALE-10", state.OrderFailed, 7)
		l := promotionLoop(t, map[string]state.OrderNode{"ALE-10": failed}, proposal("ALE-10"))
		l.deps.GitHub = prOnGitHub(7, github.PRStatusMerged)
		if _, _, err := l.prepareOrdersForCycle(mise.Brief{}, false); err != nil {
			t.Fatalf("prepareOrdersForCycle: %v", err)
		}
		if got := l.canonical.Orders["ALE-10"]; !reflect.DeepEqual(got, failed) {
			t.Fatalf("order = %+v, want it unchanged", got)
		}
		events, err := os.ReadFile(filepath.Join(l.runtimeDir, "loop-events.ndjson"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(events), `"promotion.failed"`) || !strings.Contains(string(events), "PR #7") || !strings.Contains(string(events), "merged") {
			t.Fatalf("loop events =\n%s\nwant a promotion.failed naming the merged PR #7", events)
		}
		if l.scheduleNothingUntil.IsZero() {
			t.Fatal("no cooldown after a proposal whose only order was refused")
		}
	})
	t.Run("closed", func(t *testing.T) {
		failed := deliveredOrder("ALE-10", state.OrderFailed, 7)
		l := promotionLoop(t, map[string]state.OrderNode{"ALE-10": failed}, proposal("ALE-10"))
		l.deps.GitHub = prOnGitHub(7, github.PRStatusClosed)
		if _, _, err := l.prepareOrdersForCycle(mise.Brief{}, false); err != nil {
			t.Fatalf("prepareOrdersForCycle: %v", err)
		}
		order := l.canonical.Orders["ALE-10"]
		if order.Status != state.OrderPending || order.Delivery == nil || order.Delivery.Branch != "" || order.Delivery.PRNumber != 0 {
			t.Fatalf("order = %+v, want it fresh, with no branch or PR", order)
		}
	})
}

// TestFailedPRReadRefusesTheRequeue: when GitHub cannot be read, the
// failed order's PR state is unknown, so neither a proposal nor a requeue
// command touches it. The proposal is refused loudly, naming the order and
// the error, and the command returns an error; the order stays as it is.
func TestFailedPRReadRefusesTheRequeue(t *testing.T) {
	down := func() *fakeGitHub {
		gh := prOnGitHub(7, github.PRStatusOpen)
		gh.errs = map[string]error{"ViewPR": errors.New("GitHub API unreachable")}
		return gh
	}
	t.Run("proposal", func(t *testing.T) {
		failed := deliveredOrder("ALE-10", state.OrderFailed, 7)
		l := promotionLoop(t, map[string]state.OrderNode{"ALE-10": failed}, proposal("ALE-10"))
		l.deps.GitHub = down()
		if _, _, err := l.prepareOrdersForCycle(mise.Brief{}, false); err != nil {
			t.Fatalf("prepareOrdersForCycle: %v", err)
		}
		if got := l.canonical.Orders["ALE-10"]; !reflect.DeepEqual(got, failed) {
			t.Fatalf("order = %+v, want it unchanged", got)
		}
		events, err := os.ReadFile(filepath.Join(l.runtimeDir, "loop-events.ndjson"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(events), `"promotion.failed"`) || !strings.Contains(string(events), "ALE-10") || !strings.Contains(string(events), "GitHub API unreachable") {
			t.Fatalf("loop events =\n%s\nwant a promotion.failed naming ALE-10 and the read error", events)
		}
		if !strings.Contains(l.lastPromotionError, "ALE-10") {
			t.Fatalf("next schedule prompt's promotion error = %q, want ALE-10 named", l.lastPromotionError)
		}
	})
	t.Run("requeue command", func(t *testing.T) {
		failed := deliveredOrder("ALE-10", state.OrderFailed, 7)
		l := promotionLoop(t, map[string]state.OrderNode{"ALE-10": failed})
		l.deps.GitHub = down()
		err := l.controlRequeue("ALE-10")
		if err == nil || !strings.Contains(err.Error(), "ALE-10") || !strings.Contains(err.Error(), "GitHub API unreachable") {
			t.Fatalf("requeue = %v, want an error naming ALE-10 and the read error", err)
		}
		if got := l.canonical.Orders["ALE-10"]; !reflect.DeepEqual(got, failed) {
			t.Fatalf("order = %+v, want it unchanged", got)
		}
	})
}

// TestRequeueControlFollowsTheFailedOrdersPR reads the PR before a
// requeue command too: merged is refused with an error naming it, closed
// requeues the order fresh, open resumes it on its branch and PR.
func TestRequeueControlFollowsTheFailedOrdersPR(t *testing.T) {
	for _, tt := range []struct {
		status  github.PRStatus
		refused bool
		pr      int
	}{
		{github.PRStatusMerged, true, 7},
		{github.PRStatusClosed, false, 0},
		{github.PRStatusOpen, false, 7},
	} {
		t.Run(string(tt.status), func(t *testing.T) {
			failed := deliveredOrder("ALE-10", state.OrderFailed, 7)
			l := promotionLoop(t, map[string]state.OrderNode{"ALE-10": failed})
			l.deps.GitHub = prOnGitHub(7, tt.status)
			err := l.controlRequeue("ALE-10")
			order := l.canonical.Orders["ALE-10"]
			if tt.refused {
				if err == nil || !strings.Contains(err.Error(), "PR #7") || !strings.Contains(err.Error(), "merged") {
					t.Fatalf("requeue = %v, want it refused, naming the merged PR #7", err)
				}
				if !reflect.DeepEqual(order, failed) {
					t.Fatalf("order = %+v, want it unchanged", order)
				}
				return
			}
			if err != nil {
				t.Fatalf("requeue: %v", err)
			}
			if order.Status != state.OrderPending || order.Delivery.PRNumber != tt.pr {
				t.Fatalf("order = %+v, want it pending with PR %d", order, tt.pr)
			}
		})
	}
}

// TestPromotionRefusesACompletedDeliveredOrder: a completed order's PR #8
// merged; new work cannot run on its branch. Proposing its ID again is
// refused loudly, naming the order and its PR, and the order is kept as
// it is.
func TestPromotionRefusesACompletedDeliveredOrder(t *testing.T) {
	completed := deliveredOrder("ALE-8", state.OrderCompleted, 8)
	l := promotionLoop(t, map[string]state.OrderNode{"ALE-8": completed}, proposal("ALE-8"))

	if _, _, err := l.prepareOrdersForCycle(mise.Brief{}, false); err != nil {
		t.Fatalf("prepareOrdersForCycle: %v", err)
	}
	if got := l.canonical.Orders["ALE-8"]; !reflect.DeepEqual(got, completed) {
		t.Fatalf("order = %+v, want it unchanged: %+v", got, completed)
	}
	events, err := os.ReadFile(filepath.Join(l.runtimeDir, "loop-events.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(events), `"promotion.failed"`) || !strings.Contains(string(events), "ALE-8") || !strings.Contains(string(events), "PR #8") {
		t.Fatalf("loop events =\n%s\nwant a promotion.failed naming ALE-8 and PR #8", events)
	}
	if !strings.Contains(l.lastPromotionError, "ALE-8") {
		t.Fatalf("next schedule prompt's promotion error = %q, want ALE-8 named", l.lastPromotionError)
	}
}

// TestPromotionWithEveryOrderDroppedCoolsDown: a proposal whose orders
// were all dropped, for skills that are not installed, scheduled nothing,
// so the scheduler cools down as for an empty proposal instead of running
// again at once.
func TestPromotionWithEveryOrderDroppedCoolsDown(t *testing.T) {
	l := promotionLoop(t, map[string]state.OrderNode{}, orderx.CompactOrder{
		ID: "deploy-1", Title: "deploy", Stages: []orderx.CompactStage{{Do: "deploy", With: "claude", Model: "opus"}},
	})
	if _, _, err := l.prepareOrdersForCycle(mise.Brief{}, false); err != nil {
		t.Fatalf("prepareOrdersForCycle: %v", err)
	}
	if l.scheduleNothingUntil.IsZero() {
		t.Fatal("no cooldown after a proposal whose every order was dropped")
	}
}
