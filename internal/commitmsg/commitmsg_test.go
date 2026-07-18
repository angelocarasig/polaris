package commitmsg

import (
	"strings"
	"testing"
)

func TestSanitize(t *testing.T) {
	cases := []struct {
		name, msg, want string
	}{
		{"clean", "fix: handle empty input\n", "fix: handle empty input"},
		{"body and trailers", "feat: add login\n\nLonger body.\n\nCo-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>\nClaude-Session: https://claude.ai/code/session_1\n", "feat: add login"},
		{"generated line", "fix: retry push\n\n🤖 Generated with [Claude Code](https://claude.com/claude-code)\n", "fix: retry push"},
		{"leading blank lines", "\n\n  docs: update readme  \n", "docs: update readme"},
		{"attribution first", "Co-Authored-By: someone <a@b.c>\nfix: real subject\n", "fix: real subject"},
		{"only attribution", "🤖 Generated with Claude Code\n\nSigned-off-by: x <x@y.z>\n", Fallback},
		{"first line kept as is", "Fix(scope): Capitalised.\n\nbody\n", "Fix(scope): Capitalised."},
		{"type line is not a trailer", "chore: bump deps\nRefs: #4\n", "chore: bump deps"},
	}
	for _, tc := range cases {
		if got := Sanitize(tc.msg); got != tc.want {
			t.Errorf("%s: Sanitize = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestClean(t *testing.T) {
	if !Clean("fix: a thing\n") || !Clean("fix: a thing") {
		t.Error("one-line message not clean")
	}
	if Clean("fix: a thing\n\nbody\n") {
		t.Error("message with a body is clean")
	}
}

func TestCheck(t *testing.T) {
	good := []string{
		"fix: handle empty input",
		"feat: add login (closes #12)",
		"ci: run vet on e2e",
		"chore: " + strings.Repeat("a", MaxLen-len("chore: ")),
		// A one-character subject is the minimum, as in merge.sh.
		"fix: x",
		"fix: 1",
	}
	for _, line := range good {
		if err := Check(line); err != nil {
			t.Errorf("Check(%q) = %v, want nil", line, err)
		}
	}
	bad := []string{
		"Fix: capital type",
		"fix: Capital subject",
		"fix(scope): scoped",
		"feat!: breaking",
		"fix: trailing period.",
		"update: unknown type",
		"fix: two\nlines",
		"fix:no space",
		"chore: " + strings.Repeat("a", MaxLen),
		"fix: ",
		"fix: .",
		"fix: X",
		"fix: a.",
		"fix: a\t",
	}
	for _, line := range bad {
		if err := Check(line); err == nil {
			t.Errorf("Check(%q) = nil, want an error", line)
		}
	}
}

func TestMentions(t *testing.T) {
	if got := Mentions("Co-Authored-By: CLAUDE <noreply@anthropic.com>"); len(got) != 3 {
		t.Errorf("Mentions = %v, want claude, anthropic, noreply@anthropic.com", got)
	}
	if got := Mentions("fix: handle empty input"); len(got) != 0 {
		t.Errorf("Mentions = %v, want none", got)
	}
}

func TestTruncate(t *testing.T) {
	long := "chore: " + strings.Repeat("ab ", 40)
	got := Truncate(long)
	if len([]rune(got)) > MaxLen || strings.HasSuffix(got, " ") {
		t.Errorf("Truncate = %q (%d chars)", got, len([]rune(got)))
	}
	if Truncate("fix: short") != "fix: short" {
		t.Error("Truncate changed a short line")
	}
}
