package loop

import (
	"testing"

	localtracker "github.com/angelocarasig/polaris/tracker/local"
)

// boardTracker is a tracker with a web board, as the Linear tracker is.
type boardTracker struct {
	*localtracker.Tracker
	url string
}

func (b boardTracker) BoardURL() string { return b.url }

func TestProjectLinks(t *testing.T) {
	l, _ := newEffectTestLoop(t)

	if got := l.buildLoopStateSnapshot().Links; got != (ProjectLinks{}) {
		t.Errorf("links with the local tracker and no delivery = %+v, want none", got)
	}

	l.deps.Tracker = boardTracker{url: "https://linear.app/acme/team/ENG"}
	l.deps.GitHub = newFakeGitHub()
	want := ProjectLinks{
		TrackerURL: "https://linear.app/acme/team/ENG",
		RepoURL:    "https://github.com/" + fakeGitHubRepo,
	}
	if got := l.buildLoopStateSnapshot().Links; got != want {
		t.Errorf("links = %+v, want %+v", got, want)
	}
}
