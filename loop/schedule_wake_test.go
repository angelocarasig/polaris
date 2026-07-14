package loop

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/mise"
	loopruntime "github.com/angelocarasig/polaris/runtime"
	"github.com/angelocarasig/polaris/tracker"
)

// wakeTestClock is a settable clock for scheduler wake tests.
type wakeTestClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *wakeTestClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *wakeTestClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// newSchedulerWakeTestLoop returns a loop holding a pending schedule order
// whose dispatch gets a steerable session driven by ctrl.
func newSchedulerWakeTestLoop(t *testing.T, ctrl *mockController, fm *fakeMise, clock *wakeTestClock) (*Loop, *mockRuntime) {
	t.Helper()
	projectDir := t.TempDir()
	runtimeDir := paths.New(projectDir).State
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}
	cfg := config.DefaultConfig()
	ordersPath := filepath.Join(runtimeDir, "orders.json")
	if err := writeOrdersAtomic(ordersPath, OrdersFile{Orders: []Order{scheduleOrder(cfg, "")}}); err != nil {
		t.Fatalf("write orders: %v", err)
	}
	rt := newMockRuntime()
	rt.dispatchHook = func(req loopruntime.DispatchRequest) (loopruntime.SessionHandle, error) {
		session := &mockSession{id: req.Name + "-id", status: "running", done: make(chan struct{})}
		if req.Name != scheduleOrderID {
			return session, nil
		}
		return &steerableSession{mockSession: session, ctrl: ctrl}, nil
	}
	l := New(projectDir, "polaris", cfg, Dependencies{
		Runtimes:   map[string]loopruntime.Runtime{"process": rt},
		Worktree:   &fakeWorktree{},
		Tracker:    &fakeTracker{},
		Mise:       fm,
		Monitor:    fakeMonitor{},
		Registry:   testLoopRegistry(),
		Now:        clock.Now,
		OrdersFile: ordersPath,
	})
	return l, rt
}

func (c *mockController) setBusy(busy bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.busy = busy
}

func (c *mockController) sent() (int, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sendCalls, c.lastSentMessage
}

// waitForSends waits until ctrl has received want messages and returns the
// last one.
func waitForSends(t *testing.T, ctrl *mockController, want int) string {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		calls, last := ctrl.sent()
		if calls >= want {
			if calls > want {
				t.Fatalf("scheduler messages = %d, want %d (last %q)", calls, want, last)
			}
			return last
		}
		if time.Now().After(deadline) {
			t.Fatalf("scheduler messages = %d, want %d", calls, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// assertSends checks that ctrl still has exactly want messages, after giving
// a wrongly started send time to land.
func assertSends(t *testing.T, ctrl *mockController, want int) {
	t.Helper()
	time.Sleep(30 * time.Millisecond)
	if calls, last := ctrl.sent(); calls != want {
		t.Fatalf("scheduler messages = %d, want %d (last %q)", calls, want, last)
	}
}

func runWakeCycle(t *testing.T, l *Loop) {
	t.Helper()
	if err := l.Cycle(context.Background()); err != nil {
		t.Fatalf("Cycle: %v", err)
	}
}

func todoIssue(key, title string) tracker.Issue {
	return tracker.Issue{Key: key, Title: title, State: tracker.IssueTodo}
}

func TestIdleSchedulerIsWokenWhenBacklogGainsAnItem(t *testing.T) {
	ctrl := &mockController{steerable: true, busy: true}
	fm := &fakeMise{brief: mise.Brief{Backlog: []tracker.Issue{}}}
	clock := &wakeTestClock{now: time.Date(2026, 11, 29, 23, 34, 55, 0, time.UTC)}
	l, rt := newSchedulerWakeTestLoop(t, ctrl, fm, clock)

	// The schedule order dispatches a scheduler on an empty backlog.
	runWakeCycle(t, l)
	if len(rt.calls) != 1 {
		t.Fatalf("dispatch calls = %d, want 1", len(rt.calls))
	}
	if l.activeScheduleCook() == nil {
		t.Fatal("scheduler cook not active after dispatch")
	}

	// Its turn ends ({"orders":[]}) and the session waits on stdin. An
	// unchanged backlog never wakes it.
	ctrl.setBusy(false)
	for range 3 {
		clock.advance(time.Minute)
		runWakeCycle(t, l)
	}
	assertSends(t, ctrl, 0)

	// Issue 3 is created. The wake waits out the debounce.
	fm.brief.Backlog = []tracker.Issue{todoIssue("3", "Add dark mode")}
	clock.advance(time.Second)
	runWakeCycle(t, l)
	assertSends(t, ctrl, 0)

	clock.advance(schedulerWakeDebounce)
	runWakeCycle(t, l)
	msg := waitForSends(t, ctrl, 1)
	for _, want := range []string{"[brief_changed]", `3 ("Add dark mode")`, "mise.json", "orders-next.json"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("scheduler message = %q, want it to contain %q", msg, want)
		}
	}
	if len(rt.calls) != 1 {
		t.Fatalf("dispatch calls = %d, want 1 (the live scheduler is reused)", len(rt.calls))
	}

	// The backlog the scheduler was told about stays as it is: no more turns.
	for range 3 {
		clock.advance(time.Minute)
		runWakeCycle(t, l)
	}
	assertSends(t, ctrl, 1)
}

func TestSchedulerWakeWaitsForTheTurnInProgress(t *testing.T) {
	ctrl := &mockController{steerable: true, busy: true}
	fm := &fakeMise{brief: mise.Brief{Backlog: []tracker.Issue{}}}
	clock := &wakeTestClock{now: time.Date(2026, 11, 29, 23, 34, 55, 0, time.UTC)}
	l, _ := newSchedulerWakeTestLoop(t, ctrl, fm, clock)
	runWakeCycle(t, l)

	// The backlog changes while the scheduler's first turn is still running.
	fm.brief.Backlog = []tracker.Issue{todoIssue("3", "Add dark mode")}
	for range 3 {
		clock.advance(schedulerWakeDebounce)
		runWakeCycle(t, l)
	}
	assertSends(t, ctrl, 0)
	ctrl.mu.Lock()
	interrupts := ctrl.interruptCalls
	ctrl.mu.Unlock()
	if interrupts != 0 {
		t.Fatalf("interrupt calls = %d, want 0", interrupts)
	}

	// Once the turn ends, the change is sent.
	ctrl.setBusy(false)
	runWakeCycle(t, l)
	msg := waitForSends(t, ctrl, 1)
	if !strings.Contains(msg, `3 ("Add dark mode")`) {
		t.Fatalf("scheduler message = %q, want item 3", msg)
	}
}

func TestSchedulerWakeIgnoresItemsWithOrders(t *testing.T) {
	ctrl := &mockController{steerable: true, busy: true}
	fm := &fakeMise{brief: mise.Brief{Backlog: []tracker.Issue{}}}
	clock := &wakeTestClock{now: time.Date(2026, 11, 29, 23, 34, 55, 0, time.UTC)}
	l, _ := newSchedulerWakeTestLoop(t, ctrl, fm, clock)
	runWakeCycle(t, l)

	// An order for issue 7 exists, so its tracker state moving with the
	// order's progress is not news for the scheduler.
	if err := l.emitOrderCreated(testOrder("7", "execute", "execute", "claude", "opus")); err != nil {
		t.Fatalf("emit order: %v", err)
	}
	ctrl.setBusy(false)
	fm.brief.Backlog = []tracker.Issue{{Key: "7", Title: "Fix login", State: tracker.IssueInProgress}}
	for range 3 {
		clock.advance(schedulerWakeDebounce)
		runWakeCycle(t, l)
	}
	fm.brief.Backlog = []tracker.Issue{{Key: "7", Title: "Fix login", State: tracker.IssueInReview}}
	for range 3 {
		clock.advance(schedulerWakeDebounce)
		runWakeCycle(t, l)
	}
	assertSends(t, ctrl, 0)

	// The scheduler is still there to wake: an item with no order does.
	fm.brief.Backlog = append(fm.brief.Backlog, todoIssue("8", "Add search"))
	for range 2 {
		clock.advance(schedulerWakeDebounce)
		runWakeCycle(t, l)
	}
	msg := waitForSends(t, ctrl, 1)
	if !strings.Contains(msg, `8 ("Add search")`) || strings.Contains(msg, `7 (`) {
		t.Fatalf("scheduler message = %q, want item 8 only", msg)
	}
}

func TestUnscheduledBacklogSkipsLiveAndFailedOrders(t *testing.T) {
	backlog := []tracker.Issue{
		todoIssue("1", "live"),
		todoIssue("2", "failed"),
		todoIssue("3", "completed and reopened"),
		todoIssue("4", "cancelled order"),
		todoIssue("5", "no order"),
	}
	s := state.State{Orders: map[string]state.OrderNode{
		"1": {OrderID: "1", Status: state.OrderActive},
		"2": {OrderID: "2", Status: state.OrderFailed},
		"3": {OrderID: "3", Status: state.OrderCompleted},
		"4": {OrderID: "4", Status: state.OrderCancelled},
	}}
	got := unscheduledBacklog(backlog, s)
	keys := make([]string, 0, len(got))
	for key := range got {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	if want := []string{"3", "4", "5"}; !slices.Equal(keys, want) {
		t.Fatalf("unscheduled keys = %v, want %v", keys, want)
	}
}

func TestSchedulerWakeMessageListsAtMostTenItems(t *testing.T) {
	var backlog []tracker.Issue
	var changed []string
	for i := range 13 {
		key := fmt.Sprintf("%02d", i+1)
		backlog = append(backlog, todoIssue(key, "item "+key))
		changed = append(changed, key)
	}
	msg := schedulerWakeMessage(changed, backlog, "/p/.polaris/state")
	if !strings.Contains(msg, `10 ("item 10")`) {
		t.Fatalf("message = %q, want the tenth item listed", msg)
	}
	if strings.Contains(msg, `11 ("item 11")`) {
		t.Fatalf("message = %q, want the eleventh item left out", msg)
	}
	if !strings.Contains(msg, "and 3 more (the full list is in mise.json's backlog)") {
		t.Fatalf("message = %q, want the remaining count and a pointer to mise.json", msg)
	}

	short := schedulerWakeMessage(changed[:2], backlog, "/p/.polaris/state")
	if strings.Contains(short, "more") {
		t.Fatalf("message = %q, want no remainder for two items", short)
	}
}

// waitForWakeResult waits until a wake send has reported back to l.
func waitForWakeResult(t *testing.T, l *Loop) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for len(l.schedulerWakeResults) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("wake send did not report back")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestSchedulerWakeRetriesAFailedSend(t *testing.T) {
	ctrl := &mockController{steerable: true, sendMessageErr: errors.New("stdin closed")}
	fm := &fakeMise{brief: mise.Brief{Backlog: []tracker.Issue{}}}
	clock := &wakeTestClock{now: time.Date(2026, 11, 29, 23, 34, 55, 0, time.UTC)}
	l, _ := newSchedulerWakeTestLoop(t, ctrl, fm, clock)
	runWakeCycle(t, l)

	fm.brief.Backlog = []tracker.Issue{todoIssue("3", "Add dark mode")}
	runWakeCycle(t, l)
	clock.advance(schedulerWakeDebounce)
	runWakeCycle(t, l)
	waitForSends(t, ctrl, 1)
	waitForWakeResult(t, l)

	// The failure reaches the loop: the change stays unsent and waits out
	// another debounce before the retry.
	ctrl.mu.Lock()
	ctrl.sendMessageErr = nil
	ctrl.mu.Unlock()
	runWakeCycle(t, l)
	assertSends(t, ctrl, 1)
	if l.schedulerWake.inFlight {
		t.Fatal("wake still in flight after its failure was drained")
	}

	clock.advance(schedulerWakeDebounce)
	runWakeCycle(t, l)
	msg := waitForSends(t, ctrl, 2)
	if !strings.Contains(msg, `3 ("Add dark mode")`) {
		t.Fatalf("retried message = %q, want item 3", msg)
	}
	waitForWakeResult(t, l)

	// The retry succeeded, so the baseline moved: nothing more is sent.
	for range 3 {
		clock.advance(schedulerWakeDebounce)
		runWakeCycle(t, l)
	}
	assertSends(t, ctrl, 2)
}

func TestSchedulerWakeWaitsForTheSendInFlight(t *testing.T) {
	ctrl := &mockController{steerable: true}
	fm := &fakeMise{brief: mise.Brief{Backlog: []tracker.Issue{}}}
	clock := &wakeTestClock{now: time.Date(2026, 11, 29, 23, 34, 55, 0, time.UTC)}
	l, _ := newSchedulerWakeTestLoop(t, ctrl, fm, clock)
	runWakeCycle(t, l)

	fm.brief.Backlog = []tracker.Issue{todoIssue("3", "Add dark mode")}
	runWakeCycle(t, l)
	clock.advance(schedulerWakeDebounce)
	if !l.wakeIdleScheduler() {
		t.Fatal("wakeIdleScheduler = false, want a send")
	}
	// Hold the send's report back. Until it arrives, the baseline hasn't
	// moved, but no second send starts.
	results := l.schedulerWakeResults
	l.schedulerWakeResults = make(chan schedulerWakeResult, schedulerWakeResultBuffer)
	clock.advance(schedulerWakeDebounce)
	if l.wakeIdleScheduler() {
		t.Fatal("wakeIdleScheduler = true with a send in flight, want false")
	}
	if _, ok := l.schedulerWake.seen["3"]; ok {
		t.Fatal("baseline moved before the send reported success")
	}

	// The result arrives and moves the baseline.
	l.schedulerWakeResults <- <-results
	if l.wakeIdleScheduler() {
		t.Fatal("wakeIdleScheduler = true after a successful send, want false")
	}
	if _, ok := l.schedulerWake.seen["3"]; !ok {
		t.Fatal("baseline did not move after the send succeeded")
	}
	waitForSends(t, ctrl, 1)
}
