package agent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Clock is the time Watch waits on.
type Clock interface {
	Now() time.Time
	// Sleep waits d, or until ctx ends.
	Sleep(ctx context.Context, d time.Duration) error
}

// SystemClock is the wall clock.
type SystemClock struct{}

func (SystemClock) Now() time.Time { return time.Now() }

func (SystemClock) Sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// Change is an agent whose status moved; From is empty for an agent that
// was not there when the watch began.
type Change struct {
	ID   string `json:"id"`
	From string `json:"from"`
	To   string `json:"to"`
}

// Stall is a running agent with no activity for longer than the interval
// the watch had reached.
type Stall struct {
	ID          string `json:"id"`
	IdleSeconds int    `json:"idle_seconds"`
}

// Result is why a watch returned.
type Result struct {
	Changed []Change `json:"changed,omitempty"`
	Stalled []Stall  `json:"stalled,omitempty"`
	// BlockedWaiting are blocked agents that have waited on the driver for
	// longer than the longest interval.
	BlockedWaiting []Stall `json:"blocked_waiting,omitempty"`
	// NoLiveAgents means there was nothing to wait for.
	NoLiveAgents bool `json:"no_live_agents,omitempty"`
	// NothingChanged means the call's wait passed quietly: watch again
	// with the token.
	NothingChanged bool `json:"nothing_changed,omitempty"`
	WaitedSeconds  int  `json:"waited_seconds"`
	// Token is where this watch left off: pass it to the next watch.
	Token string `json:"token"`
}

// Token is where a watch left off, so the next one carries on from it: it
// compares with the statuses this one saw, keeps backing off from its
// interval, and does not report again what this one reported.
type Token struct {
	Statuses       map[string]string `json:"statuses"`
	IntervalMillis int64             `json:"interval_ms"`
	// Reported holds each stalled or long-blocked agent a watch reported,
	// with the activity it had then.
	Reported map[string]Report `json:"reported"`
}

// Report is when a watch reported an agent stalled or blocked, and the
// agent's last activity then.
type Report struct {
	Activity time.Time `json:"activity"`
	At       time.Time `json:"at"`
}

// Encode is the token as a single URL-safe word.
func (t Token) Encode() string {
	data, _ := json.Marshal(t)
	return base64.RawURLEncoding.EncodeToString(data)
}

// DecodeToken reads a token Encode made.
func DecodeToken(s string) (*Token, error) {
	data, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil {
		return nil, fmt.Errorf("watch token is not one a watch printed: %w", err)
	}
	var t Token
	if err := json.Unmarshal(data, &t); err != nil || t.Statuses == nil {
		return nil, errors.New("watch token is not one a watch printed")
	}
	return &t, nil
}

// savedToken is watch.json: the last token a watch of the order printed.
type savedToken struct {
	Token string `json:"token"`
}

// TokenPath is where the loop keeps the last watch token of an order's
// watcher, so one that lost it, compacted or restarted, carries on from it.
// The driver, watcher "", keeps the order's; an agent watching, such as a
// teacher watching its student, keeps its own beside its brief, so neither
// takes the other's changes as seen.
func TokenPath(runtimeDir, orderID, watcher string) string {
	if watcher == "" {
		return filepath.Join(runtimeDir, "orders", orderID, "watch.json")
	}
	return filepath.Join(AgentDir(runtimeDir, orderID, watcher), "watch.json")
}

// EncodeSavedToken is watch.json's content for token.
func EncodeSavedToken(token string) ([]byte, error) {
	if _, err := DecodeToken(token); err != nil {
		return nil, err
	}
	return json.Marshal(savedToken{Token: token})
}

// ReadSavedToken returns the watcher's saved token for the order (see
// TokenPath), or nil when there is none or it cannot be read: the next
// watch then starts afresh.
func ReadSavedToken(runtimeDir, orderID, watcher string) (*Token, error) {
	data, err := os.ReadFile(TokenPath(runtimeDir, orderID, watcher))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var saved savedToken
	if err := json.Unmarshal(data, &saved); err != nil {
		return nil, nil
	}
	token, err := DecodeToken(saved.Token)
	if err != nil {
		return nil, nil
	}
	return token, nil
}

// MaxWait is the longest one watch call waits, so the call fits in a
// driver's Bash call, which Polaris lets run 10 minutes.
const MaxWait = 9 * time.Minute

// Watch is one check-in of the driver's loop: it waits once, then reports
// what changed, a running agent that looks stalled, or that nothing did.
// The driver calls it again with the token, and each call waits twice as
// long as the one before, from first up to longest, so one call never
// outlives the shell that runs it. An agent stalls when it has had no
// activity for longer than the call's wait, so the bar rises as the checks
// spread out. A blocked agent waits on the driver, so it is reported only
// once it has waited longer than longest. It returns at once when no agent
// is live.
//
// With since, the token of the last watch, a change made since then is
// reported at once, the wait is twice the one that watch made, and an
// agent it reported is reported again only after new activity, or once
// longest has passed since the report.
//
// wake, when not nil, signals that the agents may have changed; the wait
// then ends as soon as one has, so the backoff only spaces out the check-ins
// for stalls.
func Watch(ctx context.Context, read func() ([]Status, error), clock Clock, wake <-chan struct{}, first, longest time.Duration, since *Token) (Result, error) {
	if first <= 0 || longest < first {
		return Result{}, errors.New("watch intervals need 0 < min <= max")
	}
	if longest > MaxWait {
		return Result{}, fmt.Errorf("watch max %v is over %v, the longest one call may wait", longest, MaxWait)
	}
	start := clock.Now()
	current, err := read()
	if err != nil {
		return Result{}, err
	}
	interval := first
	was := statusMap(current)
	reported := map[string]Report{}
	if since != nil {
		was = since.Statuses
		for id, r := range since.Reported {
			reported[id] = r
		}
		last := time.Duration(since.IntervalMillis) * time.Millisecond
		if changed := changes(was, current); len(changed) > 0 {
			return finish(Result{Changed: changed}, current, min(max(last, first), longest), reported, clock, start), nil
		}
		interval = min(max(last*2, first), longest)
	}
	if !anyLive(current) {
		return finish(Result{NoLiveAgents: true}, current, interval, reported, clock, start), nil
	}

	current, err = waitForChange(ctx, read, clock, wake, was, start.Add(interval))
	if err != nil {
		return Result{}, err
	}
	if changed := changes(was, current); len(changed) > 0 {
		// An agent moved before the wait was up: the driver hears at once,
		// and the next wait keeps this one's length.
		return finish(Result{Changed: changed}, current, interval, reported, clock, start), nil
	}
	now := clock.Now()
	result := Result{Changed: changes(was, current)}
	for _, s := range current {
		idle := now.Sub(s.LastActivity)
		var list *[]Stall
		switch {
		case s.Status == "running" && idle > interval:
			list = &result.Stalled
		case s.Status == "blocked" && idle > longest:
			list = &result.BlockedWaiting
		default:
			continue
		}
		if r, ok := reported[s.ID]; ok && r.Activity.Equal(s.LastActivity) && now.Sub(r.At) < longest {
			continue
		}
		*list = append(*list, Stall{ID: s.ID, IdleSeconds: int(idle.Seconds())})
		reported[s.ID] = Report{Activity: s.LastActivity, At: now}
	}
	result.NothingChanged = len(result.Changed) == 0 && len(result.Stalled) == 0 && len(result.BlockedWaiting) == 0
	return finish(result, current, interval, reported, clock, start), nil
}

// WakeRecheck is how often a watch with a wake channel reads the agents
// anyway, in case a wake was missed.
const WakeRecheck = 15 * time.Second

// waitForChange waits until deadline and returns the agents as they stand
// then. With wake, which signals that the agents may have changed, it reads
// them on each signal, and every WakeRecheck, and returns as soon as one
// moved from was. Without wake it waits out the deadline in one sleep.
func waitForChange(ctx context.Context, read func() ([]Status, error), clock Clock, wake <-chan struct{}, was map[string]string, deadline time.Time) ([]Status, error) {
	if wake == nil {
		if err := clock.Sleep(ctx, deadline.Sub(clock.Now())); err != nil {
			return nil, err
		}
		return read()
	}
	for {
		remaining := deadline.Sub(clock.Now())
		if remaining <= 0 {
			return read()
		}
		if err := sleepUntilWoken(ctx, clock, wake, min(remaining, WakeRecheck)); err != nil {
			return nil, err
		}
		current, err := read()
		if err != nil {
			return nil, err
		}
		if len(changes(was, current)) > 0 || !clock.Now().Before(deadline) {
			return current, nil
		}
	}
}

// sleepUntilWoken sleeps d, or until wake signals or ctx ends. Only ctx
// ending is an error.
func sleepUntilWoken(ctx context.Context, clock Clock, wake <-chan struct{}, d time.Duration) error {
	woken, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		select {
		case <-wake:
			cancel()
		case <-stop:
		}
	}()
	if err := clock.Sleep(woken, d); err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return nil
}

// finish fills in how long the watch waited and the token for the next.
func finish(result Result, current []Status, interval time.Duration, reported map[string]Report, clock Clock, start time.Time) Result {
	statuses := statusMap(current)
	for id := range reported {
		if _, ok := statuses[id]; !ok {
			delete(reported, id)
		}
	}
	result.WaitedSeconds = int(clock.Now().Sub(start).Seconds())
	result.Token = Token{Statuses: statuses, IntervalMillis: interval.Milliseconds(), Reported: reported}.Encode()
	return result
}

func statusMap(statuses []Status) map[string]string {
	m := make(map[string]string, len(statuses))
	for _, s := range statuses {
		m[s.ID] = s.Status
	}
	return m
}

// changes lists the agents whose status differs from was, in current's
// order; an agent was did not have changes from "".
func changes(was map[string]string, current []Status) []Change {
	var out []Change
	for _, s := range current {
		if from, seen := was[s.ID]; !seen || from != s.Status {
			out = append(out, Change{ID: s.ID, From: from, To: s.Status})
		}
	}
	return out
}

func anyLive(statuses []Status) bool {
	for _, s := range statuses {
		if isLive(s.Status) {
			return true
		}
	}
	return false
}
