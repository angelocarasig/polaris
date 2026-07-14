package github

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// PRStatus is GitHub's pull request state as reported by gh.
type PRStatus string

const (
	PRStatusOpen   PRStatus = "OPEN"
	PRStatusClosed PRStatus = "CLOSED"
	PRStatusMerged PRStatus = "MERGED"
)

func parsePRStatus(raw string) (PRStatus, error) {
	switch status := PRStatus(raw); status {
	case PRStatusOpen, PRStatusClosed, PRStatusMerged:
		return status, nil
	default:
		return "", fmt.Errorf("unexpected pull request state %q (want OPEN, CLOSED or MERGED)", raw)
	}
}

// PRRef identifies a pull request.
type PRRef struct {
	Number int
	URL    string
}

// CreatePRInput describes a new pull request.
type CreatePRInput struct {
	Branch string // head branch, already pushed
	Title  string
	// BodyFile is read by gh. Paths referenced inside it, such as
	// ![alt](./shot.png), resolve relative to the file's directory.
	BodyFile    string
	Attachments []Attachment
	Draft       bool
}

// Attachment is an image or video uploaded with gh --attach.
type Attachment struct {
	Path string
	// Alt is image alt text. It is dropped for videos: they render as a
	// player, and gh rejects alt text on them ("cannot set alt text on video").
	Alt string
}

// videoExts are the extensions gh uploads as a video player.
var videoExts = map[string]bool{".mp4": true, ".mov": true, ".m4v": true, ".webm": true}

func (a Attachment) flagValue() (string, error) {
	path := strings.TrimSpace(a.Path)
	if path == "" {
		return "", errors.New("attachment path is empty")
	}
	// gh splits '<file>#<alt>' on '#', so a '#' in the path would be misread.
	if strings.Contains(path, "#") {
		return "", fmt.Errorf("attachment path %q contains '#', which gh reads as the alt-text separator", path)
	}
	alt := strings.Join(strings.Fields(a.Alt), " ")
	if alt == "" || videoExts[strings.ToLower(filepath.Ext(path))] {
		return path, nil
	}
	return path + "#" + alt, nil
}

// PRState is a pull request as observed on GitHub.
type PRState struct {
	Number   int
	URL      string
	State    PRStatus
	Draft    bool
	HeadRef  string
	BaseRef  string
	HeadSHA  string
	MergeSHA string // mergeCommit.oid; empty until merged
	MergedAt time.Time
	ClosedAt time.Time
	Files    []string
	Reviews  []Review
	Comments []Comment
}

// Review is a submitted PR review.
type Review struct {
	ID          string
	Author      string
	State       string // APPROVED, CHANGES_REQUESTED, COMMENTED, DISMISSED, PENDING
	Body        string
	SubmittedAt time.Time
	CommitSHA   string
}

// Comment is a PR conversation comment (not attached to a line).
type Comment struct {
	ID        string
	Author    string
	Body      string
	CreatedAt time.Time
	URL       string
}

// LineComment is a review comment attached to a file line.
type LineComment struct {
	ID        int64
	Body      string
	Path      string
	Line      int // 0 when GitHub reports no current line (outdated comment)
	CreatedAt time.Time
	Author    string
}

// PRSummary is the subset of PR fields returned by PRForBranch.
type PRSummary struct {
	Number  int
	URL     string
	State   PRStatus
	HeadSHA string
	Draft   bool
}

// Wire shapes for gh JSON output.

type ghLogin struct {
	Login string `json:"login"`
}

type ghOID struct {
	OID string `json:"oid"`
}

type ghPRView struct {
	Number      int       `json:"number"`
	URL         string    `json:"url"`
	State       string    `json:"state"`
	IsDraft     bool      `json:"isDraft"`
	HeadRefName string    `json:"headRefName"`
	HeadRefOid  string    `json:"headRefOid"`
	BaseRefName string    `json:"baseRefName"`
	MergeCommit *ghOID    `json:"mergeCommit"`
	MergedAt    time.Time `json:"mergedAt"`
	ClosedAt    time.Time `json:"closedAt"`
	Reviews     []struct {
		ID          string    `json:"id"`
		Author      ghLogin   `json:"author"`
		State       string    `json:"state"`
		Body        string    `json:"body"`
		SubmittedAt time.Time `json:"submittedAt"`
		Commit      ghOID     `json:"commit"`
	} `json:"reviews"`
	Comments []struct {
		ID        string    `json:"id"`
		Author    ghLogin   `json:"author"`
		Body      string    `json:"body"`
		CreatedAt time.Time `json:"createdAt"`
		URL       string    `json:"url"`
	} `json:"comments"`
	Files []struct {
		Path string `json:"path"`
	} `json:"files"`
}

func (v ghPRView) toState() (PRState, error) {
	status, err := parsePRStatus(v.State)
	if err != nil {
		return PRState{}, err
	}
	if v.Number <= 0 {
		return PRState{}, fmt.Errorf("pull request number %d is invalid", v.Number)
	}
	out := PRState{
		Number:   v.Number,
		URL:      v.URL,
		State:    status,
		Draft:    v.IsDraft,
		HeadRef:  v.HeadRefName,
		BaseRef:  v.BaseRefName,
		HeadSHA:  v.HeadRefOid,
		MergedAt: v.MergedAt,
		ClosedAt: v.ClosedAt,
		Files:    make([]string, 0, len(v.Files)),
		Reviews:  make([]Review, 0, len(v.Reviews)),
		Comments: make([]Comment, 0, len(v.Comments)),
	}
	if v.MergeCommit != nil {
		out.MergeSHA = v.MergeCommit.OID
	}
	for _, f := range v.Files {
		out.Files = append(out.Files, f.Path)
	}
	for _, r := range v.Reviews {
		out.Reviews = append(out.Reviews, Review{
			ID:          r.ID,
			Author:      r.Author.Login,
			State:       r.State,
			Body:        r.Body,
			SubmittedAt: r.SubmittedAt,
			CommitSHA:   r.Commit.OID,
		})
	}
	for _, c := range v.Comments {
		out.Comments = append(out.Comments, Comment{
			ID:        c.ID,
			Author:    c.Author.Login,
			Body:      c.Body,
			CreatedAt: c.CreatedAt,
			URL:       c.URL,
		})
	}
	return out, nil
}

type ghLineComment struct {
	ID        int64     `json:"id"`
	Body      string    `json:"body"`
	Path      string    `json:"path"`
	Line      *int      `json:"line"`
	CreatedAt time.Time `json:"created_at"`
	User      ghLogin   `json:"user"`
}

type ghPRListItem struct {
	Number     int    `json:"number"`
	URL        string `json:"url"`
	State      string `json:"state"`
	HeadRefOid string `json:"headRefOid"`
	IsDraft    bool   `json:"isDraft"`
}
