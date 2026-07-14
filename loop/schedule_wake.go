package loop

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/angelocarasig/polaris/internal/mode"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/tracker"
)

// schedulerWakeDebounce is how long a change to the unscheduled backlog must
// hold before the idle scheduler is told about it, so a burst of edits (an
// issue created, then refined) costs one scheduler turn.
const schedulerWakeDebounce = 5 * time.Second

// schedulerWake is what the live scheduler session last saw of the
// unscheduled backlog, and the change waiting to be sent to it.
//
// The scheduler session is persistent: after a turn it waits on stdin rather
// than exiting, so its schedule order stays live and no new schedule order is
// injected when the mise changes. The loop starts a new turn instead, but
// only for the backlog items no order covers yet: an order's own progress
// moves its issue through tracker states, and that must not wake the
// scheduler.
type schedulerWake struct {
	// sessionID is the scheduler session the baseline belongs to.
	sessionID string
	// seen maps each unscheduled backlog item's key to its fingerprint as
	// the scheduler last saw it.
	seen map[string]string
	// pending identifies the change waiting to be sent, and pendingSince
	// is when it was first seen.
	pending      string
	pendingSince time.Time
	// inFlight is set while a wake's send hasn't reported back.
	inFlight bool
}

// schedulerWakeResult reports a wake's send back to the loop goroutine.
type schedulerWakeResult struct {
	sessionID string
	// seen is the unscheduled backlog the message told the scheduler about.
	seen map[string]string
	err  error
}

// schedulerWakeResultBuffer bounds the wake results waiting to be drained.
// At most one send per session is in flight, so the buffer only fills if
// many sessions are replaced within one cycle.
const schedulerWakeResultBuffer = 8

// schedulerWakeMaxItems is the most changed items a wake message lists.
const schedulerWakeMaxItems = 10

// schedulerWakeSendTimeout bounds one wake's send.
const schedulerWakeSendTimeout = 10 * time.Second

// unscheduledBacklog returns a fingerprint per backlog item that no order in
// s covers. An order covers its issue while it is live or failed: the loop
// forwards a failure to the scheduler itself, and recovery is its call.
func unscheduledBacklog(backlog []tracker.Issue, s state.State) map[string]string {
	out := make(map[string]string, len(backlog))
	for _, issue := range backlog {
		key := strings.TrimSpace(issue.Key)
		if key == "" {
			continue
		}
		if order, ok := s.Orders[key]; ok && (!order.Status.IsTerminal() || order.Status == state.OrderFailed) {
			continue
		}
		data, err := json.Marshal(issue)
		if err != nil {
			continue
		}
		out[key] = string(data)
	}
	return out
}

// baselineSchedulerWake records the unscheduled backlog a scheduler session
// starts from.
func (l *Loop) baselineSchedulerWake(sessionID string) {
	l.schedulerWake = schedulerWake{
		sessionID: sessionID,
		seen:      unscheduledBacklog(l.backlog, l.canonical),
	}
}

// activeScheduleCook returns the live scheduler cook, or nil.
func (l *Loop) activeScheduleCook() *cookHandle {
	for _, cook := range l.cooks.activeCooksByOrder {
		if isScheduleStage(cook.stage) {
			return cook
		}
	}
	return nil
}

// wakeIdleScheduler starts a new scheduler turn when backlog items no order
// covers were added or changed since the scheduler last saw the backlog. It
// waits until the change has held for schedulerWakeDebounce and the
// scheduler's current turn is over; it never interrupts a turn. The baseline
// moves only once the send reports success, so a failed send is retried. It
// reports whether it started a send.
func (l *Loop) wakeIdleScheduler() bool {
	l.drainSchedulerWakeResults()
	cook := l.activeScheduleCook()
	if cook == nil || cook.session == nil {
		l.schedulerWake = schedulerWake{}
		return false
	}
	if l.schedulerWake.sessionID != cook.session.ID() {
		// A session the loop didn't dispatch this run, such as an adopted
		// one, starts from the backlog as it is now.
		l.baselineSchedulerWake(cook.session.ID())
		return false
	}
	if !(mode.ModeGate{}).CanSchedule(l.canonical.Mode) {
		return false
	}

	current := unscheduledBacklog(l.backlog, l.canonical)
	changed := changedBacklogKeys(l.schedulerWake.seen, current)
	if len(changed) == 0 {
		// Items that left the backlog or gained an order drop out, so one
		// that returns later counts as new.
		l.schedulerWake.seen = current
		l.schedulerWake.pending = ""
		l.schedulerWake.pendingSince = time.Time{}
		return false
	}

	now := l.deps.Now()
	fingerprint := backlogChangeFingerprint(changed, current)
	if l.schedulerWake.pending != fingerprint {
		l.schedulerWake.pending = fingerprint
		l.schedulerWake.pendingSince = now
	}
	if now.Sub(l.schedulerWake.pendingSince) < schedulerWakeDebounce {
		return false
	}

	if l.schedulerWake.inFlight {
		return false
	}
	controller := cook.session.Controller()
	if !controller.Steerable() || !controller.Idle() {
		return false
	}

	msg := schedulerWakeMessage(changed, l.backlog, l.runtimeDir)
	sessionID := cook.session.ID()
	results := l.schedulerWakeResultsChan()
	l.schedulerWake.inFlight = true
	l.logger.Info("backlog changed, waking idle scheduler",
		"session", sessionID, "items", strings.Join(changed, ","))
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), schedulerWakeSendTimeout)
		defer cancel()
		results <- schedulerWakeResult{
			sessionID: sessionID,
			seen:      current,
			err:       controller.SendMessage(ctx, msg),
		}
	}()
	return true
}

// schedulerWakeResultsChan returns the channel wake sends report on,
// creating it for loops built without New.
func (l *Loop) schedulerWakeResultsChan() chan schedulerWakeResult {
	if l.schedulerWakeResults == nil {
		l.schedulerWakeResults = make(chan schedulerWakeResult, schedulerWakeResultBuffer)
	}
	return l.schedulerWakeResults
}

// drainSchedulerWakeResults applies every reported wake send. A successful
// send moves the baseline to what the message described; a failed one leaves
// the baseline, so the change is sent again after another debounce. Results
// for a replaced session are dropped.
func (l *Loop) drainSchedulerWakeResults() {
	results := l.schedulerWakeResultsChan()
	for {
		select {
		case result := <-results:
			if result.sessionID != l.schedulerWake.sessionID {
				continue
			}
			l.schedulerWake.inFlight = false
			if result.err != nil {
				l.logger.Warn("failed to wake scheduler", "session", result.sessionID, "err", result.err)
				l.schedulerWake.pendingSince = l.deps.Now()
				continue
			}
			l.schedulerWake.seen = result.seen
		default:
			return
		}
	}
}

// changedBacklogKeys returns the sorted keys in current that are missing from
// seen or have a different fingerprint there.
func changedBacklogKeys(seen, current map[string]string) []string {
	var changed []string
	for key, fingerprint := range current {
		if prev, ok := seen[key]; !ok || prev != fingerprint {
			changed = append(changed, key)
		}
	}
	slices.Sort(changed)
	return changed
}

// backlogChangeFingerprint identifies a pending change, so a further edit
// restarts the debounce.
func backlogChangeFingerprint(changed []string, current map[string]string) string {
	var b strings.Builder
	for _, key := range changed {
		b.WriteString(key)
		b.WriteByte(0)
		b.WriteString(current[key])
		b.WriteByte(0)
	}
	return b.String()
}

// schedulerWakeMessage is the user turn that tells the scheduler which
// backlog items changed. It lists at most schedulerWakeMaxItems of them and
// leaves the rest to mise.json.
func schedulerWakeMessage(changed []string, backlog []tracker.Issue, runtimeDir string) string {
	titles := make(map[string]string, len(backlog))
	for _, issue := range backlog {
		titles[strings.TrimSpace(issue.Key)] = strings.TrimSpace(issue.Title)
	}
	listed := changed[:min(len(changed), schedulerWakeMaxItems)]
	items := make([]string, 0, len(listed))
	for _, key := range listed {
		items = append(items, fmt.Sprintf("%s (%q)", key, titles[key]))
	}
	list := strings.Join(items, ", ")
	if more := len(changed) - len(listed); more > 0 {
		list += fmt.Sprintf(", and %d more (the full list is in mise.json's backlog)", more)
	}
	return fmt.Sprintf("[brief_changed] The backlog changed: new or updated items with no order: %s. "+
		"Re-read %s and write %s.",
		list,
		filepath.Join(runtimeDir, "mise.json"),
		filepath.Join(runtimeDir, "orders-next.json"))
}
