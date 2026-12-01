package loop

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/angelocarasig/polaris/github"
)

var _ GitHub = (*github.Client)(nil)
var _ GitHub = (*fakeGitHub)(nil)

// fakeGitHub is an in-memory GitHub for loop tests. It models PRs and remote
// branches, records every call, and can fail any method via errs.
type fakeGitHub struct {
	mu sync.Mutex

	prs     map[int]*github.PRState
	bodies  map[int]string // PR body as GitHub stores it, uploads replaced
	uploads int
	// baseCommits are the SHAs CommitRefs reports on the base; it reports
	// every other SHA as a PR commit.
	baseCommits  map[string]bool
	lineComments map[int][]github.LineComment
	branches     map[string]string // remote branch -> head SHA
	nextNumber   int

	calls []string
	errs  map[string]error // method name -> error to return
}

func newFakeGitHub() *fakeGitHub {
	return &fakeGitHub{
		prs:          map[int]*github.PRState{},
		bodies:       map[int]string{},
		lineComments: map[int][]github.LineComment{},
		branches:     map[string]string{},
		nextNumber:   1,
		errs:         map[string]error{},
	}
}

// record logs a call and returns the injected error for method, if any.
// Callers must hold f.mu.
func (f *fakeGitHub) record(method string, args ...any) error {
	f.calls = append(f.calls, fmt.Sprintf("%s%v", method, args))
	return f.errs[method]
}

// fakeGitHubRepo is the delivery repository every fakeGitHub reports.
const fakeGitHubRepo = "polaris-test/delivery"

func (f *fakeGitHub) Repository() string { return fakeGitHubRepo }

func (f *fakeGitHub) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

// SetRemoteHead sets a remote branch's SHA, as if pushed elsewhere.
func (f *fakeGitHub) SetRemoteHead(branch, sha string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.branches[branch] = sha
}

// UpdatePR mutates a PR in place, e.g. to simulate a merge on GitHub.
func (f *fakeGitHub) UpdatePR(number int, mutate func(*github.PRState)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if pr, ok := f.prs[number]; ok {
		mutate(pr)
	}
}

func (f *fakeGitHub) pr(number int) (*github.PRState, error) {
	pr, ok := f.prs[number]
	if !ok {
		return nil, fmt.Errorf("fake github: no PR #%d", number)
	}
	return pr, nil
}

func (f *fakeGitHub) Push(_ context.Context, branch string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("Push", branch); err != nil {
		return err
	}
	if _, ok := f.branches[branch]; !ok {
		f.branches[branch] = ""
	}
	return nil
}

func (f *fakeGitHub) CreatePR(_ context.Context, in github.CreatePRInput) (github.PRRef, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("CreatePR", in.Branch, in.Title, in.Draft); err != nil {
		return github.PRRef{}, err
	}
	if _, ok := f.branches[in.Branch]; !ok {
		return github.PRRef{}, fmt.Errorf("fake github: branch %q not pushed", in.Branch)
	}
	number := f.nextNumber
	f.nextNumber++
	url := fmt.Sprintf("https://github.com/fake/repo/pull/%d", number)
	f.prs[number] = &github.PRState{
		Number:  number,
		URL:     url,
		State:   github.PRStatusOpen,
		Draft:   in.Draft,
		HeadRef: in.Branch,
		BaseRef: "main",
		HeadSHA: f.branches[in.Branch],
	}
	f.storeBody(number, in.BodyFile, in.Attachments)
	return github.PRRef{Number: number, URL: url}, nil
}

func (f *fakeGitHub) EditPR(_ context.Context, number int, bodyFile string, attachments []github.Attachment) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("EditPR", number, bodyFile, len(attachments)); err != nil {
		return err
	}
	if _, err := f.pr(number); err != nil {
		return err
	}
	f.storeBody(number, bodyFile, attachments)
	return nil
}

// storeBody keeps the body file's text as GitHub would: each reference to
// an attachment, by its name relative to the body file, becomes an upload
// URL. An unreadable body file stores nothing. Callers must hold f.mu.
func (f *fakeGitHub) storeBody(number int, bodyFile string, attachments []github.Attachment) {
	data, err := os.ReadFile(bodyFile)
	if err != nil {
		return
	}
	body := string(data)
	for _, a := range attachments {
		f.uploads++
		rel, err := filepath.Rel(filepath.Dir(bodyFile), a.Path)
		if err != nil {
			continue
		}
		body = strings.ReplaceAll(body, "]("+filepath.ToSlash(rel)+")",
			fmt.Sprintf("](https://github.com/user-attachments/assets/fake-%d)", f.uploads))
	}
	f.bodies[number] = body
}

func (f *fakeGitHub) CommitRefs(_ context.Context, number int, shas []string) (map[string]github.CommitRef, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("CommitRefs", number, len(shas)); err != nil {
		return nil, err
	}
	refs := make(map[string]github.CommitRef, len(shas))
	for _, sha := range shas {
		refs[sha] = github.CommitRef{SHA: sha, InPR: !f.baseCommits[sha]}
	}
	return refs, nil
}

func (f *fakeGitHub) PRBody(_ context.Context, number int) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("PRBody", number); err != nil {
		return "", err
	}
	if _, err := f.pr(number); err != nil {
		return "", err
	}
	return f.bodies[number], nil
}

// Body returns a PR's stored body.
func (f *fakeGitHub) Body(number int) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.bodies[number]
}

// PRCount returns how many PRs exist.
func (f *fakeGitHub) PRCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.prs)
}

func (f *fakeGitHub) setDraft(method string, number int, draft bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record(method, number); err != nil {
		return err
	}
	pr, err := f.pr(number)
	if err != nil {
		return err
	}
	pr.Draft = draft
	return nil
}

func (f *fakeGitHub) MarkReady(_ context.Context, number int) error {
	return f.setDraft("MarkReady", number, false)
}

func (f *fakeGitHub) MarkDraft(_ context.Context, number int) error {
	return f.setDraft("MarkDraft", number, true)
}

func (f *fakeGitHub) ClosePR(_ context.Context, number int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("ClosePR", number); err != nil {
		return err
	}
	pr, err := f.pr(number)
	if err != nil {
		return err
	}
	if pr.State == github.PRStatusOpen {
		pr.State = github.PRStatusClosed
	}
	return nil
}

func (f *fakeGitHub) CommentPR(_ context.Context, number int, body string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("CommentPR", number); err != nil {
		return err
	}
	pr, err := f.pr(number)
	if err != nil {
		return err
	}
	pr.Comments = append(pr.Comments, github.Comment{
		ID:   fmt.Sprintf("IC_fake_%d", len(pr.Comments)+1),
		Body: body,
	})
	return nil
}

func (f *fakeGitHub) ViewPR(_ context.Context, number int) (github.PRState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("ViewPR", number); err != nil {
		return github.PRState{}, err
	}
	pr, err := f.pr(number)
	if err != nil {
		return github.PRState{}, err
	}
	out := *pr
	out.Files = append([]string(nil), pr.Files...)
	out.Reviews = append([]github.Review(nil), pr.Reviews...)
	out.Comments = append([]github.Comment(nil), pr.Comments...)
	return out, nil
}

func (f *fakeGitHub) LineComments(_ context.Context, number int) ([]github.LineComment, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("LineComments", number); err != nil {
		return nil, err
	}
	if _, err := f.pr(number); err != nil {
		return nil, err
	}
	return append([]github.LineComment{}, f.lineComments[number]...), nil
}

func (f *fakeGitHub) PRForBranch(_ context.Context, branch string) (github.PRSummary, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("PRForBranch", branch); err != nil {
		return github.PRSummary{}, false, err
	}
	numbers := make([]int, 0, len(f.prs))
	for n, pr := range f.prs {
		if pr.HeadRef == branch {
			numbers = append(numbers, n)
		}
	}
	if len(numbers) == 0 {
		return github.PRSummary{}, false, nil
	}
	sort.Ints(numbers)
	pr := f.prs[numbers[len(numbers)-1]] // most recent, like gh pr list --limit 1
	return github.PRSummary{Number: pr.Number, URL: pr.URL, State: pr.State, HeadSHA: pr.HeadSHA, Draft: pr.Draft}, true, nil
}

func (f *fakeGitHub) DeleteRemoteBranch(_ context.Context, branch string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("DeleteRemoteBranch", branch); err != nil {
		return err
	}
	delete(f.branches, branch) // idempotent, like the real client's 422 handling
	return nil
}

func (f *fakeGitHub) RemoteHead(_ context.Context, base string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("RemoteHead", base); err != nil {
		return "", err
	}
	sha, ok := f.branches[base]
	if !ok {
		return "", fmt.Errorf("fake github: %s: %w", base, github.ErrRemoteRefNotFound)
	}
	return sha, nil
}

func (f *fakeGitHub) Fetch(_ context.Context, base string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.record("Fetch", base)
}

// PushLease pushes branch when its remote head is expect ("" meaning no
// such branch); the pushed head is not modelled, so it records "pushed".
func (f *fakeGitHub) PushLease(_ context.Context, branch, expect string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("PushLease", branch, expect); err != nil {
		return err
	}
	if got, ok := f.branches[branch]; ok != (expect != "") || (ok && got != expect) {
		return fmt.Errorf("fake github: stale lease on %s: remote at %q, lease %q", branch, got, expect)
	}
	f.branches[branch] = "pushed"
	return nil
}

func TestFakeGitHubLifecycle(t *testing.T) {
	ctx := context.Background()
	gh := newFakeGitHub()
	deps := Dependencies{GitHub: gh}

	if _, err := deps.GitHub.CreatePR(ctx, github.CreatePRInput{Branch: "polaris/o1", Title: "T", BodyFile: "b.md"}); err == nil {
		t.Fatal("CreatePR before Push should fail")
	}

	gh.SetRemoteHead("polaris/o1", "abc")
	ref, err := deps.GitHub.CreatePR(ctx, github.CreatePRInput{Branch: "polaris/o1", Title: "T", BodyFile: "b.md", Draft: true})
	if err != nil {
		t.Fatalf("CreatePR: %v", err)
	}
	summary, found, err := deps.GitHub.PRForBranch(ctx, "polaris/o1")
	if err != nil || !found || summary.Number != ref.Number || !summary.Draft || summary.HeadSHA != "abc" {
		t.Fatalf("PRForBranch = %#v, %v, %v", summary, found, err)
	}
	if err := deps.GitHub.MarkReady(ctx, ref.Number); err != nil {
		t.Fatalf("MarkReady: %v", err)
	}
	if err := deps.GitHub.CommentPR(ctx, ref.Number, "hello"); err != nil {
		t.Fatalf("CommentPR: %v", err)
	}

	gh.UpdatePR(ref.Number, func(pr *github.PRState) {
		pr.State = github.PRStatusMerged
		pr.MergeSHA = "def"
	})
	pr, err := deps.GitHub.ViewPR(ctx, ref.Number)
	if err != nil {
		t.Fatalf("ViewPR: %v", err)
	}
	if pr.Draft || pr.State != github.PRStatusMerged || pr.MergeSHA != "def" || len(pr.Comments) != 1 {
		t.Fatalf("ViewPR = %#v", pr)
	}

	for range 2 {
		if err := deps.GitHub.DeleteRemoteBranch(ctx, "polaris/o1"); err != nil {
			t.Fatalf("DeleteRemoteBranch: %v", err)
		}
	}
	if _, err := deps.GitHub.RemoteHead(ctx, "polaris/o1"); !errors.Is(err, github.ErrRemoteRefNotFound) {
		t.Fatalf("RemoteHead after delete = %v, want ErrRemoteRefNotFound", err)
	}

	injected := errors.New("boom")
	gh.errs["Push"] = injected
	if err := deps.GitHub.Push(ctx, "polaris/o2"); !errors.Is(err, injected) {
		t.Fatalf("Push err = %v, want injected error", err)
	}
	if got := len(gh.Calls()); got != 10 {
		t.Fatalf("recorded %d calls, want 10: %q", got, gh.Calls())
	}
}
