package loop

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/angelocarasig/polaris/config"
	lineartracker "github.com/angelocarasig/polaris/tracker/linear"
	localtracker "github.com/angelocarasig/polaris/tracker/local"
)

func linearConfig(keyEnv string) config.Config {
	cfg := config.DefaultConfig()
	cfg.Tracker.Linear.Team = "ENG"
	cfg.Tracker.Linear.APIKeyEnv = keyEnv
	return cfg
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestDefaultTrackerIsLocalWithoutLinear(t *testing.T) {
	tr, err := defaultTracker(t.TempDir(), config.DefaultConfig(), discardLogger())
	if err != nil {
		t.Fatalf("defaultTracker: %v", err)
	}
	if _, ok := tr.(*localtracker.Tracker); !ok {
		t.Fatalf("tracker = %T, want *local.Tracker", tr)
	}
}

func TestDefaultTrackerIsLinearWithTeamAndKey(t *testing.T) {
	t.Setenv("POLARIS_TEST_LINEAR_KEY", "lin_api_test")
	tr, err := defaultTracker(t.TempDir(), linearConfig("POLARIS_TEST_LINEAR_KEY"), discardLogger())
	if err != nil {
		t.Fatalf("defaultTracker: %v", err)
	}
	if _, ok := tr.(*lineartracker.Tracker); !ok {
		t.Fatalf("tracker = %T, want *linear.Tracker", tr)
	}
}

func TestDefaultTrackerMissingLinearKey(t *testing.T) {
	t.Setenv("POLARIS_TEST_LINEAR_KEY", " ")
	want := "POLARIS_TEST_LINEAR_KEY not set; [tracker.linear] needs it"

	if _, err := defaultTracker(t.TempDir(), linearConfig("POLARIS_TEST_LINEAR_KEY"), discardLogger()); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("defaultTracker err = %v, want %q", err, want)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	if _, err := StartTracker(context.Background(), t.TempDir(), linearConfig("POLARIS_TEST_LINEAR_KEY"), logger); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("StartTracker err = %v, want %q", err, want)
	}

	// A loop built without StartTracker reports the error from its tracker.
	l := New(t.TempDir(), "polaris", linearConfig("POLARIS_TEST_LINEAR_KEY"), Dependencies{Logger: logger})
	if _, err := l.deps.Tracker.ListEligible(context.Background()); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("ListEligible err = %v, want %q", err, want)
	}
}
