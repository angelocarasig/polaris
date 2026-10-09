package github

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

const prURL = "https://github.com/angelocarasig/sandbox/pull/7"

func TestCreatePRArgs(t *testing.T) {
	f := newFakeGH(t, `  "pr create "*) echo "`+prURL+`" ;;`)
	f.client.Base = "develop"

	ref, err := f.client.CreatePR(context.Background(), CreatePRInput{
		Branch:   "polaris/order-42",
		Title:    "Add login screen",
		BodyFile: "/proof/pr-body.md",
		Draft:    true,
		Attachments: []Attachment{
			{Path: "/proof/login.png", Alt: "The login\nerror state"},
			{Path: "/proof/demo.mp4"},
		},
	})
	if err != nil {
		t.Fatalf("CreatePR: %v", err)
	}
	if ref != (PRRef{Number: 7, URL: prURL}) {
		t.Fatalf("ref = %#v", ref)
	}
	f.onlyCall("pr", "create",
		"--head", "polaris/order-42",
		"--base", "develop",
		"--title", "Add login screen",
		"--body-file", "/proof/pr-body.md",
		"--draft",
		"--attach", "/proof/login.png#The login error state",
		"--attach", "/proof/demo.mp4",
	)
}

func TestCreatePRNotDraftDefaultsBaseToMain(t *testing.T) {
	f := newFakeGH(t, `  "pr create "*) echo "`+prURL+`" ;;`)

	if _, err := f.client.CreatePR(context.Background(), CreatePRInput{
		Branch: "b", Title: "T", BodyFile: "body.md",
	}); err != nil {
		t.Fatalf("CreatePR: %v", err)
	}
	f.onlyCall("pr", "create", "--head", "b", "--base", "main", "--title", "T", "--body-file", "body.md")
}

func TestCreatePRPartialAttachmentFailureReturnsRef(t *testing.T) {
	f := newFakeGH(t, `  "pr create "*) echo "`+prURL+`"; echo "upload failed: demo.mp4" >&2; exit 1 ;;`)

	ref, err := f.client.CreatePR(context.Background(), CreatePRInput{
		Branch: "b", Title: "T", BodyFile: "body.md",
		Attachments: []Attachment{{Path: "demo.mp4"}},
	})
	if err == nil {
		t.Fatal("expected error for partial attachment failure")
	}
	if ref.Number != 7 {
		t.Fatalf("ref = %#v, want PR 7 despite the error", ref)
	}
	var cmdErr *CommandError
	if !errors.As(err, &cmdErr) || !strings.Contains(cmdErr.Stderr, "upload failed") {
		t.Fatalf("err = %v, want CommandError carrying stderr", err)
	}
}

func TestCreatePRFailureWithoutURL(t *testing.T) {
	f := newFakeGH(t, `  "pr create "*) echo "a pull request already exists" >&2; exit 1 ;;`)

	ref, err := f.client.CreatePR(context.Background(), CreatePRInput{Branch: "b", Title: "T", BodyFile: "body.md"})
	if err == nil || ref != (PRRef{}) {
		t.Fatalf("ref, err = %#v, %v; want zero ref and error", ref, err)
	}
}

func TestCreatePRRejectsBadInputWithoutCallingGH(t *testing.T) {
	cases := map[string]CreatePRInput{
		"empty branch":    {Title: "T", BodyFile: "b.md"},
		"flag branch":     {Branch: "--force", Title: "T", BodyFile: "b.md"},
		"empty title":     {Branch: "b", BodyFile: "b.md"},
		"empty body file": {Branch: "b", Title: "T"},
		"hash in path":    {Branch: "b", Title: "T", BodyFile: "b.md", Attachments: []Attachment{{Path: "shot#1.png"}}},
		"empty path":      {Branch: "b", Title: "T", BodyFile: "b.md", Attachments: []Attachment{{Alt: "x"}}},
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFakeGH(t, "")
			if _, err := f.client.CreatePR(context.Background(), in); err == nil {
				t.Fatal("expected validation error")
			}
			f.noCalls()
		})
	}
}

func TestEditPRArgs(t *testing.T) {
	f := newFakeGH(t, "")

	err := f.client.EditPR(context.Background(), 7, "/proof/pr-body.md", []Attachment{{Path: "/proof/after.png", Alt: "After"}})
	if err != nil {
		t.Fatalf("EditPR: %v", err)
	}
	f.onlyCall("pr", "edit", "7", "--body-file", "/proof/pr-body.md", "--attach", "/proof/after.png#After")
}

func TestEditPRAttachOnlyKeepsBody(t *testing.T) {
	f := newFakeGH(t, "")

	if err := f.client.EditPR(context.Background(), 7, "", []Attachment{{Path: "a.png"}}); err != nil {
		t.Fatalf("EditPR: %v", err)
	}
	f.onlyCall("pr", "edit", "7", "--attach", "a.png")
}

func TestEditPRNothingToChange(t *testing.T) {
	f := newFakeGH(t, "")
	if err := f.client.EditPR(context.Background(), 7, " ", nil); err == nil {
		t.Fatal("expected error when neither body nor attachments are given")
	}
	f.noCalls()
}

func TestSimplePRCommandArgs(t *testing.T) {
	cases := []struct {
		name string
		call func(c *Client) error
		want []string
	}{
		{"MarkReady", func(c *Client) error { return c.MarkReady(context.Background(), 7) }, []string{"pr", "ready", "7"}},
		{"MarkDraft", func(c *Client) error { return c.MarkDraft(context.Background(), 7) }, []string{"pr", "ready", "7", "--undo"}},
		{"ClosePR", func(c *Client) error { return c.ClosePR(context.Background(), 7) }, []string{"pr", "close", "7"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeGH(t, "")
			if err := tc.call(f.client); err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			f.onlyCall(tc.want...)
		})
	}
}

func TestPRNumberValidation(t *testing.T) {
	f := newFakeGH(t, "")
	ctx := context.Background()
	checks := map[string]error{
		"EditPR":    f.client.EditPR(ctx, 0, "b.md", nil),
		"MarkReady": f.client.MarkReady(ctx, 0),
		"MarkDraft": f.client.MarkDraft(ctx, -1),
		"ClosePR":   f.client.ClosePR(ctx, 0),
		"CommentPR": f.client.CommentPR(ctx, 0, "hi"),
	}
	_, viewErr := f.client.ViewPR(ctx, 0)
	checks["ViewPR"] = viewErr
	_, lineErr := f.client.LineComments(ctx, 0)
	checks["LineComments"] = lineErr
	for name, err := range checks {
		if err == nil {
			t.Errorf("%s accepted an invalid PR number", name)
		}
	}
	f.noCalls()
}

func TestCommentPRSendsBodyOnStdin(t *testing.T) {
	f := newFakeGH(t, "")
	body := "--not-a-flag\nSecond line with `code`."

	if err := f.client.CommentPR(context.Background(), 7, body); err != nil {
		t.Fatalf("CommentPR: %v", err)
	}
	f.onlyCall("pr", "comment", "7", "--body-file", "-")
	got, err := os.ReadFile(f.stdin)
	if err != nil {
		t.Fatalf("read stdin capture: %v", err)
	}
	if string(got) != body {
		t.Fatalf("stdin = %q, want %q", got, body)
	}
}

func TestViewPROpen(t *testing.T) {
	f := newFakeGH(t, `  "pr view 7 "*) cat "$TESTDATA/pr_view_open.json" ;;`)

	pr, err := f.client.ViewPR(context.Background(), 7)
	if err != nil {
		t.Fatalf("ViewPR: %v", err)
	}
	f.onlyCall("pr", "view", "7", "--json",
		"number,url,state,isDraft,headRefName,headRefOid,baseRefName,mergeCommit,mergedAt,closedAt,reviews,comments,files")

	want := PRState{
		Number:  7,
		URL:     prURL,
		State:   PRStatusOpen,
		Draft:   true,
		HeadRef: "polaris/order-42",
		BaseRef: "main",
		HeadSHA: "1111111111111111111111111111111111111111",
		Files:   []string{"main.go", "docs/readme.md"},
		Reviews: []Review{{
			ID:          "PRR_kwDOAAABc84",
			Author:      "angelocarasig",
			State:       "COMMENTED",
			Body:        "Looks close.",
			SubmittedAt: time.Date(2026, 11, 20, 11, 0, 0, 0, time.UTC),
			CommitSHA:   "1111111111111111111111111111111111111111",
		}},
		Comments: []Comment{{
			ID:        "IC_kwDOAAABc84",
			Author:    "angelocarasig",
			Body:      "Please rename the helper.",
			CreatedAt: time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC),
			URL:       prURL + "#issuecomment-1",
		}},
	}
	if !reflect.DeepEqual(pr, want) {
		t.Fatalf("PRState mismatch\n got: %#v\nwant: %#v", pr, want)
	}
}

func TestViewPRMerged(t *testing.T) {
	f := newFakeGH(t, `  "pr view 7 "*) cat "$TESTDATA/pr_view_merged.json" ;;`)

	pr, err := f.client.ViewPR(context.Background(), 7)
	if err != nil {
		t.Fatalf("ViewPR: %v", err)
	}
	merged := time.Date(2026, 11, 21, 9, 30, 0, 0, time.UTC)
	if pr.State != PRStatusMerged || pr.Draft {
		t.Fatalf("state/draft = %s/%v", pr.State, pr.Draft)
	}
	if pr.MergeSHA != "3333333333333333333333333333333333333333" {
		t.Fatalf("MergeSHA = %q, want mergeCommit.oid", pr.MergeSHA)
	}
	if pr.HeadSHA != "2222222222222222222222222222222222222222" {
		t.Fatalf("HeadSHA = %q", pr.HeadSHA)
	}
	if !pr.MergedAt.Equal(merged) || !pr.ClosedAt.Equal(merged) {
		t.Fatalf("MergedAt/ClosedAt = %v/%v", pr.MergedAt, pr.ClosedAt)
	}
	if len(pr.Reviews) != 0 || len(pr.Comments) != 0 {
		t.Fatalf("expected empty reviews and comments, got %#v / %#v", pr.Reviews, pr.Comments)
	}
}

func TestViewPRRejectsUnknownState(t *testing.T) {
	f := newFakeGH(t, `  "pr view 7 "*) cat "$TESTDATA/pr_view_bad_state.json" ;;`)

	if _, err := f.client.ViewPR(context.Background(), 7); err == nil || !strings.Contains(err.Error(), "QUEUED") {
		t.Fatalf("err = %v, want unexpected-state error", err)
	}
}

func TestViewPRRejectsMalformedJSON(t *testing.T) {
	f := newFakeGH(t, `  "pr view 7 "*) echo "not json" ;;`)

	if _, err := f.client.ViewPR(context.Background(), 7); err == nil {
		t.Fatal("expected decode error")
	}
}

func TestLineCommentsPaginated(t *testing.T) {
	f := newFakeGH(t, `  "api repos/{owner}/{repo}/pulls/7/comments --paginate") cat "$TESTDATA/line_comments_paginated.json" ;;`)

	comments, err := f.client.LineComments(context.Background(), 7)
	if err != nil {
		t.Fatalf("LineComments: %v", err)
	}
	f.onlyCall("api", "repos/{owner}/{repo}/pulls/7/comments", "--paginate")
	want := []LineComment{
		{ID: 101, Body: "Off-by-one here.", Path: "main.go", Line: 12, CreatedAt: time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC), Author: "angelocarasig"},
		{ID: 102, Body: "This line moved.", Path: "docs/readme.md", Line: 0, CreatedAt: time.Date(2026, 11, 20, 12, 5, 0, 0, time.UTC), Author: "reviewer-bot"},
	}
	if !reflect.DeepEqual(comments, want) {
		t.Fatalf("comments mismatch\n got: %#v\nwant: %#v", comments, want)
	}
}

func TestLineCommentsEmpty(t *testing.T) {
	f := newFakeGH(t, `  "api "*) echo "[]" ;;`)

	comments, err := f.client.LineComments(context.Background(), 7)
	if err != nil {
		t.Fatalf("LineComments: %v", err)
	}
	if comments == nil || len(comments) != 0 {
		t.Fatalf("comments = %#v, want empty non-nil slice", comments)
	}
}

func TestPRForBranchFound(t *testing.T) {
	f := newFakeGH(t, `  "pr list "*) cat "$TESTDATA/pr_list_found.json" ;;`)

	summary, found, err := f.client.PRForBranch(context.Background(), "polaris/order-42")
	if err != nil || !found {
		t.Fatalf("PRForBranch = %v, %v", found, err)
	}
	f.onlyCall("pr", "list", "--head", "polaris/order-42", "--state", "all",
		"--json", "number,url,state,headRefOid,isDraft", "--limit", "1")
	want := PRSummary{Number: 7, URL: prURL, State: PRStatusOpen, HeadSHA: "1111111111111111111111111111111111111111", Draft: true}
	if summary != want {
		t.Fatalf("summary = %#v, want %#v", summary, want)
	}
}

// TestMergedPRs lists the PRs merged into the base branch since a day, for
// the dashboard's PRs merged per month.
func TestMergedPRs(t *testing.T) {
	f := newFakeGH(t, `  "pr list "*) cat "$TESTDATA/pr_list_merged.json" ;;`)

	prs, err := f.client.MergedPRs(context.Background(), time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("MergedPRs: %v", err)
	}
	f.onlyCall("pr", "list", "--state", "merged", "--base", "main", "--search", "merged:>=2026-09-01",
		"--json", "number,title,mergedAt", "--limit", "1000")
	want := []MergedPR{
		{Number: 41, Title: "Pinch to zoom in the reader", MergedAt: time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)},
		{Number: 39, Title: "Library sort", MergedAt: time.Date(2026, 10, 3, 8, 30, 0, 0, time.UTC)},
		{Number: 37, Title: "Fix the login error", MergedAt: time.Date(2026, 10, 1, 23, 59, 59, 0, time.UTC)},
	}
	if !reflect.DeepEqual(prs, want) {
		t.Fatalf("prs = %#v\nwant %#v", prs, want)
	}
}

func TestPRForBranchNotFound(t *testing.T) {
	f := newFakeGH(t, `  "pr list "*) cat "$TESTDATA/pr_list_empty.json" ;;`)

	summary, found, err := f.client.PRForBranch(context.Background(), "polaris/order-42")
	if err != nil || found || summary != (PRSummary{}) {
		t.Fatalf("PRForBranch = %#v, %v, %v; want not found", summary, found, err)
	}
}

func TestDeleteRemoteBranch(t *testing.T) {
	cases := []struct {
		name    string
		arm     string
		wantErr bool
	}{
		{"deleted", "", false},
		{"already gone (422)", `  "api "*) echo "gh: Reference does not exist (HTTP 422)" >&2; exit 1 ;;`, false},
		{"forbidden (403)", `  "api "*) echo "gh: Resource not accessible (HTTP 403)" >&2; exit 1 ;;`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeGH(t, tc.arm)
			err := f.client.DeleteRemoteBranch(context.Background(), "polaris/order-42")
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			f.onlyCall("api", "-X", "DELETE", "repos/{owner}/{repo}/git/refs/heads/polaris/order-42")
		})
	}
}

func TestCommandErrorCarriesExitCodeAndStderr(t *testing.T) {
	f := newFakeGH(t, `  "pr ready "*) echo "not a draft" >&2; exit 4 ;;`)

	err := f.client.MarkReady(context.Background(), 7)
	var cmdErr *CommandError
	if !errors.As(err, &cmdErr) {
		t.Fatalf("err = %T %v, want *CommandError", err, err)
	}
	if cmdErr.ExitCode != 4 || !strings.Contains(err.Error(), "not a draft") {
		t.Fatalf("CommandError = %#v", cmdErr)
	}
}

func TestParsePRURLLastMatchWins(t *testing.T) {
	out := []byte("Creating pull request for b into main\n\nhttps://github.com/o/r/pull/12\n")
	ref, err := parsePRURL(out)
	if err != nil || ref.Number != 12 || ref.URL != "https://github.com/o/r/pull/12" {
		t.Fatalf("parsePRURL = %#v, %v", ref, err)
	}
}
