package linear

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestPrepareBoardURLTeamReadsWorkspaceOnce(t *testing.T) {
	fake, srv := newFakeLinear(t, reply{file: "organization_acme.json"})
	tr := newTestTracker(srv, teamOptions(), time.Now)
	ctx := context.Background()

	if got := tr.BoardURL(); got != "" {
		t.Fatalf("BoardURL before PrepareBoardURL = %q, want empty", got)
	}
	for range 2 {
		if err := tr.PrepareBoardURL(ctx); err != nil {
			t.Fatalf("PrepareBoardURL: %v", err)
		}
	}
	if got, want := tr.BoardURL(), "https://linear.app/acme/team/ENG"; got != want {
		t.Errorf("BoardURL = %q, want %q", got, want)
	}
	requests := fake.requests()
	if len(requests) != 1 {
		t.Fatalf("sent %d requests, want 1", len(requests))
	}
	if !strings.Contains(requests[0].query, "organization { urlKey }") {
		t.Errorf("query = %s, want the organization's urlKey", requests[0].query)
	}
}

func TestPrepareBoardURLProjectUsesProjectURL(t *testing.T) {
	fake, srv := newFakeLinear(t, reply{file: "project_url.json"})
	tr := newTestTracker(srv, Options{Project: "abc123", Label: "polaris"}, time.Now)

	if err := tr.PrepareBoardURL(context.Background()); err != nil {
		t.Fatalf("PrepareBoardURL: %v", err)
	}
	if got, want := tr.BoardURL(), "https://linear.app/acme/project/launch-abc123"; got != want {
		t.Errorf("BoardURL = %q, want %q", got, want)
	}
	vars := fake.requests()[0].variables
	want := jsonValue(t, map[string]any{"slugId": map[string]any{"eq": "abc123"}})
	if got := jsonValue(t, vars["filter"]); !reflect.DeepEqual(got, want) {
		t.Errorf("filter = %v, want %v", got, want)
	}
}

func TestPrepareBoardURLFailureLeavesNoLink(t *testing.T) {
	_, srv := newFakeLinear(t,
		reply{status: http.StatusInternalServerError},
	)
	tr := newTestTracker(srv, teamOptions(), time.Now)

	if err := tr.PrepareBoardURL(context.Background()); err == nil {
		t.Fatal("PrepareBoardURL succeeded, want an error")
	}
	if got := tr.BoardURL(); got != "" {
		t.Errorf("BoardURL after a failure = %q, want empty", got)
	}
}

func TestTeamBoardURLEscapes(t *testing.T) {
	if got, want := teamBoardURL("a b", "ENG"), "https://linear.app/a%20b/team/ENG"; got != want {
		t.Errorf("teamBoardURL = %q, want %q", got, want)
	}
}
