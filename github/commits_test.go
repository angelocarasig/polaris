package github

import (
	"context"
	"fmt"
	"testing"
)

// TestCommitRefs sorts the SHAs proof names: a PR commit by its SHA or a
// prefix, a commit whose message was rewritten after the proof by its tree,
// a commit on the base, and others left out.
func TestCommitRefs(t *testing.T) {
	clone, _ := newGitPair(t)
	base := runGit(t, clone, "rev-parse", "HEAD")
	runGit(t, clone, "checkout", "-b", "polaris/order-1")
	runGit(t, clone, "commit", "--allow-empty", "-m", "feat: one")
	first := runGit(t, clone, "rev-parse", "HEAD")
	writeFile(t, clone+"/a.txt", "a\n")
	runGit(t, clone, "add", "a.txt")
	runGit(t, clone, "commit", "-m", "feat: two")
	second := runGit(t, clone, "rev-parse", "HEAD")
	// The commit proof was registered at, before its message was rewritten.
	stale := runGit(t, clone, "commit-tree", second+"^{tree}", "-p", first, "-m", "feat: two\n\nCo-Authored-By: x")
	// A commit that is neither in the PR nor on the base.
	writeFile(t, clone+"/b.txt", "b\n")
	runGit(t, clone, "add", "b.txt")
	runGit(t, clone, "commit", "-m", "feat: elsewhere")
	other := runGit(t, clone, "rev-parse", "HEAD")

	f := newFakeGH(t, fmt.Sprintf(`  "pr view 3 --json commits") echo '{"commits":[{"oid":"%s"},{"oid":"%s"}]}' ;;`, first, second))
	f.client.Dir = clone
	f.client.Env = append(f.client.Env, gitEnv...)

	refs, err := f.client.CommitRefs(context.Background(), 3, []string{first, second[:7], stale, base, other, "zzzzzzz", "abc"})
	if err != nil {
		t.Fatalf("CommitRefs: %v", err)
	}
	want := map[string]CommitRef{
		first:      {SHA: first, InPR: true},
		second[:7]: {SHA: second, InPR: true},
		stale:      {SHA: second, InPR: true},
		base:       {SHA: base},
	}
	if len(refs) != len(want) {
		t.Fatalf("refs = %v, want %v", refs, want)
	}
	for sha, ref := range want {
		if refs[sha] != ref {
			t.Errorf("refs[%s] = %+v, want %+v", sha, refs[sha], ref)
		}
	}
}
