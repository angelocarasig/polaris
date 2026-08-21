package agent

import (
	"context"
	"errors"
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
	NoLiveAgents  bool `json:"no_live_agents,omitempty"`
	WaitedSeconds int  `json:"waited_seconds"`
}

// Watch is the driver's check-in loop. It waits until an agent's status
// changes or a running agent looks stalled, checking after first, then twice
// as long each time up to longest. An agent stalls when it has had no
// activity for longer than the current interval, so the bar rises as the
// checks spread out. A blocked agent waits on the driver, so it is reported
// only once it has waited longer than longest. It returns at once when no
// agent is live.
func Watch(ctx context.Context, read func() ([]Status, error), clock Clock, first, longest time.Duration) (Result, error) {
	if first <= 0 || longest < first {
		return Result{}, errors.New("watch intervals need 0 < min <= max")
	}
	start := clock.Now()
	baseline, err := read()
	if err != nil {
		return Result{}, err
	}
	if !anyLive(baseline) {
		return Result{NoLiveAgents: true}, nil
	}
	was := make(map[string]string, len(baseline))
	for _, s := range baseline {
		was[s.ID] = s.Status
	}

	interval := first
	for {
		if err := clock.Sleep(ctx, interval); err != nil {
			return Result{}, err
		}
		now, err := read()
		if err != nil {
			return Result{}, err
		}
		var result Result
		for _, s := range now {
			if from, seen := was[s.ID]; !seen || from != s.Status {
				result.Changed = append(result.Changed, Change{ID: s.ID, From: from, To: s.Status})
			}
			idle := clock.Now().Sub(s.LastActivity)
			switch {
			case s.Status == "running" && idle > interval:
				result.Stalled = append(result.Stalled, Stall{ID: s.ID, IdleSeconds: int(idle.Seconds())})
			case s.Status == "blocked" && idle > longest:
				result.BlockedWaiting = append(result.BlockedWaiting, Stall{ID: s.ID, IdleSeconds: int(idle.Seconds())})
			}
		}
		if len(result.Changed) > 0 || len(result.Stalled) > 0 || len(result.BlockedWaiting) > 0 {
			result.WaitedSeconds = int(clock.Now().Sub(start).Seconds())
			return result, nil
		}
		interval = min(interval*2, longest)
	}
}

func anyLive(statuses []Status) bool {
	for _, s := range statuses {
		if isLive(s.Status) {
			return true
		}
	}
	return false
}
