package loop

import (
	"context"
	"log/slog"
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/angelocarasig/polaris/monitor"
)

type recordingMonitor struct {
	tracked [][]string
}

func (m *recordingMonitor) RunOnce(_ context.Context, tracked []string) ([]monitor.SessionMeta, error) {
	m.tracked = append(m.tracked, slices.Sorted(slices.Values(tracked)))
	return nil, nil
}

// TestMonitorPassTracksOnlyLiveSessions hands the monitor the sessions the
// loop runs: its cooks, the sessions it adopted at startup and an in-flight
// bootstrap. The monitor signals no other session, so a stale process.json
// can never point it at an unrelated process.
func TestMonitorPassTracksOnlyLiveSessions(t *testing.T) {
	rec := &recordingMonitor{}
	l := &Loop{
		logger: slog.New(slog.NewTextHandler(os.Stderr, nil)),
		deps:   Dependencies{Monitor: rec},
		cooks: cookTracker{
			activeCooksByOrder: map[string]*cookHandle{
				"42": {session: &mockSession{id: "cook-42"}},
			},
			adoptedSessions: []string{"adopted-7"},
		},
		bootstrapInFlight: &cookHandle{session: &mockSession{id: "bootstrap-1"}},
	}

	l.runMonitorPass(context.Background())

	want := [][]string{{"adopted-7", "bootstrap-1", "cook-42"}}
	if !reflect.DeepEqual(rec.tracked, want) {
		t.Fatalf("tracked = %v, want %v", rec.tracked, want)
	}
}
