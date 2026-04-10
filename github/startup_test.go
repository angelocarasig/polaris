package github

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

const (
	armVersionOK  = `  "--version") echo "gh version 2.104.0 (2026-11-12)"; echo "https://github.com/cli/cli/releases/tag/v2.104.0" ;;`
	armAuthOK     = `  "auth status --hostname github.com") echo "Logged in to github.com" >&2 ;;`
	armRepoWrite  = `  "repo view --json viewerPermission") cat "$TESTDATA/repo_view_write.json" ;;`
	armRepoRead   = `  "repo view --json viewerPermission") cat "$TESTDATA/repo_view_read.json" ;;`
	armAuthFailed = `  "auth status --hostname github.com") echo "You are not logged into any GitHub hosts." >&2; exit 1 ;;`
)

func TestCheckStartupPasses(t *testing.T) {
	f := newFakeGH(t, strings.Join([]string{armVersionOK, armAuthOK, armRepoWrite}, "\n"))

	if err := f.client.CheckStartup(context.Background()); err != nil {
		t.Fatalf("CheckStartup: %v", err)
	}
	calls := f.calls()
	if len(calls) != 3 {
		t.Fatalf("calls = %q, want 3", calls)
	}
	assertArgs(t, calls[0], []string{"--version"})
	assertArgs(t, calls[1], []string{"auth", "status", "--hostname", "github.com"})
	assertArgs(t, calls[2], []string{"repo", "view", "--json", "viewerPermission"})
}

func TestCheckStartupFailures(t *testing.T) {
	cases := []struct {
		name      string
		arms      []string
		wantCheck StartupCheck
		wantFix   string
		wantCalls int
	}{
		{
			name:      "gh too old",
			arms:      []string{`  "--version") echo "gh version 2.98.3 (2026-06-01)" ;;`},
			wantCheck: CheckVersion,
			wantFix:   "upgrade gh to 2.99.0",
			wantCalls: 1,
		},
		{
			name:      "gh version unreadable",
			arms:      []string{`  "--version") echo "hub 2.14" ;;`},
			wantCheck: CheckVersion,
			wantFix:   "install gh 2.99.0",
			wantCalls: 1,
		},
		{
			name:      "not logged in",
			arms:      []string{armVersionOK, armAuthFailed},
			wantCheck: CheckAuth,
			wantFix:   "run gh auth login",
			wantCalls: 2,
		},
		{
			name:      "read-only permission",
			arms:      []string{armVersionOK, armAuthOK, armRepoRead},
			wantCheck: CheckPermission,
			wantFix:   "write access",
			wantCalls: 3,
		},
		{
			name:      "no GitHub remote",
			arms:      []string{armVersionOK, armAuthOK, `  "repo view "*) echo "no git remotes found" >&2; exit 1 ;;`},
			wantCheck: CheckPermission,
			wantFix:   "git remote add origin",
			wantCalls: 3,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeGH(t, strings.Join(tc.arms, "\n"))

			err := f.client.CheckStartup(context.Background())
			var startupErr *StartupError
			if !errors.As(err, &startupErr) {
				t.Fatalf("err = %T %v, want *StartupError", err, err)
			}
			if startupErr.Check != tc.wantCheck {
				t.Fatalf("Check = %s, want %s", startupErr.Check, tc.wantCheck)
			}
			if !strings.Contains(startupErr.Fix, tc.wantFix) || !strings.Contains(err.Error(), tc.wantFix) {
				t.Fatalf("Fix = %q, want it to contain %q", startupErr.Fix, tc.wantFix)
			}
			if got := len(f.calls()); got != tc.wantCalls {
				t.Fatalf("calls = %d, want %d (checks stop at the first failure)", got, tc.wantCalls)
			}
		})
	}
}

func TestCheckStartupGHMissing(t *testing.T) {
	client := &Client{Bin: filepath.Join(t.TempDir(), "no-such-gh"), Dir: t.TempDir()}

	err := client.CheckStartup(context.Background())
	var startupErr *StartupError
	if !errors.As(err, &startupErr) || startupErr.Check != CheckVersion {
		t.Fatalf("err = %v, want version StartupError", err)
	}
	if !strings.Contains(startupErr.Fix, "install gh") {
		t.Fatalf("Fix = %q", startupErr.Fix)
	}
}

func TestParseGHVersion(t *testing.T) {
	cases := map[string]Version{
		"gh version 2.104.0 (2026-11-12)\n": {2, 104, 0},
		"gh version 2.99.0":                 {2, 99, 0},
		"gh version 3.0.1 (dev)":            {3, 0, 1},
	}
	for in, want := range cases {
		got, err := parseGHVersion([]byte(in))
		if err != nil || got != want {
			t.Errorf("parseGHVersion(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, v := range []Version{{2, 99, 0}, {2, 104, 0}, {3, 0, 0}} {
		if v.Less(MinGHVersion) {
			t.Errorf("%s should satisfy the minimum %s", v, MinGHVersion)
		}
	}
	for _, v := range []Version{{2, 98, 9}, {1, 200, 0}} {
		if !v.Less(MinGHVersion) {
			t.Errorf("%s should fail the minimum %s", v, MinGHVersion)
		}
	}
}
