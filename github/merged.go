package github

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// mergedLimit caps how many merged PRs one MergedPRs call reads.
const mergedLimit = 1000

// MergedPR is a PR merged into the base branch.
type MergedPR struct {
	Number   int
	Title    string
	MergedAt time.Time
}

// MergedPRs lists the PRs merged into the base branch on or after since's
// day, newest first, at most mergedLimit of them.
func (c *Client) MergedPRs(ctx context.Context, since time.Time) ([]MergedPR, error) {
	out, err := c.gh(ctx, "",
		"pr", "list",
		"--state", "merged",
		"--base", c.base(),
		"--search", "merged:>="+since.UTC().Format(time.DateOnly),
		"--json", "number,title,mergedAt",
		"--limit", fmt.Sprint(mergedLimit),
	)
	if err != nil {
		return nil, err
	}
	var items []struct {
		Number   int       `json:"number"`
		Title    string    `json:"title"`
		MergedAt time.Time `json:"mergedAt"`
	}
	if err := json.Unmarshal(out, &items); err != nil {
		return nil, fmt.Errorf("decode gh pr list of merged PRs: %w", err)
	}
	prs := make([]MergedPR, 0, len(items))
	for _, item := range items {
		prs = append(prs, MergedPR{Number: item.Number, Title: item.Title, MergedAt: item.MergedAt.UTC()})
	}
	return prs, nil
}
