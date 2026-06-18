package loop

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/angelocarasig/polaris/internal/shellx"
	"github.com/angelocarasig/polaris/internal/stringx"
	"github.com/angelocarasig/polaris/mise"
)

func buildCookPrompt(orderID string, stage Stage, plan []string, title string, rationale string, resumePrompt string) string {
	var header string
	if len(plan) > 0 {
		header = fmt.Sprintf("[order:%s] Work on plan: %s", orderID, strings.Join(plan, ", "))
	} else {
		header = fmt.Sprintf("[order:%s] Work backlog item %s", orderID, orderID)
	}
	if t := strings.TrimSpace(title); t != "" {
		header += "\nTask: " + t
	}
	parts := []string{header}
	if skill := strings.TrimSpace(stage.Skill); skill != "" {
		parts = append(parts, fmt.Sprintf("Use Skill(%s) for methodology.", skill))
	}
	if strings.TrimSpace(stage.Prompt) != "" {
		parts = append(parts, strings.TrimSpace(stage.Prompt))
	}
	if strings.TrimSpace(rationale) != "" {
		parts = append(parts, "Context: "+strings.TrimSpace(rationale))
	}
	if strings.TrimSpace(stage.ExtraPrompt) != "" {
		parts = append(parts, "Scheduling context: "+strings.TrimSpace(stage.ExtraPrompt))
	}
	if strings.TrimSpace(resumePrompt) != "" {
		parts = append(parts, resumePrompt)
	}
	return strings.Join(parts, "\n\n")
}

// titleFromPrompt derives a short title from the first few words of a prompt.
func titleFromPrompt(prompt string, maxWords int) string {
	words := strings.Fields(prompt)
	if len(words) <= maxWords {
		return strings.Join(words, " ")
	}
	return strings.Join(words[:maxWords], " ") + "..."
}

func nonEmpty(value, fallback string) string {
	return stringx.NonEmpty(value, fallback)
}

// OrderWorktreeName returns the name of the worktree, under
// .polaris/worktrees, that every stage of the order shares.
func OrderWorktreeName(orderID string) string {
	return orderWorktreeName(orderID)
}

// orderWorktreeName returns the worktree name every stage of an order shares.
// It is dasherized so it stays fs-safe. When dasherizing changes the ID (it
// is cut to length, or has other characters), a short hash of the ID keeps
// two such IDs from sharing a worktree.
func orderWorktreeName(orderID string) string {
	id := strings.TrimSpace(orderID)
	name := shellx.SanitizeToken(id, "order")
	if name == id {
		return name
	}
	sum := sha256.Sum256([]byte(id))
	return truncateToken(name, 39) + "-" + hex.EncodeToString(sum[:4])
}

// orderBranchMaxLen caps an order branch name's length.
const orderBranchMaxLen = 60

// orderBranchName returns the branch an order's stages commit to: the tracker
// key and title when the order has a tracker key, otherwise
// polaris/<orderID>-<title>. It is lowercase [a-z0-9-/] with dashes collapsed,
// at most orderBranchMaxLen characters.
func orderBranchName(orderID, trackerKey, title string) string {
	branch := "polaris/" + shellx.SanitizeToken(orderID+" "+title, "order")
	if key := strings.TrimSpace(trackerKey); key != "" {
		branch = shellx.SanitizeToken(key+" "+title, "order")
	}
	if len(branch) > orderBranchMaxLen {
		branch = branch[:orderBranchMaxLen]
	}
	return strings.TrimRight(branch, "-/")
}

func truncateToken(token string, maxLen int) string {
	if maxLen <= 0 {
		return ""
	}
	token = strings.Trim(token, "-")
	if token == "" {
		return ""
	}
	if len(token) <= maxLen {
		return token
	}
	token = token[:maxLen]
	return strings.Trim(token, "-")
}

func (l *Loop) scheduleNothingCooldownActive() bool {
	return !l.scheduleNothingUntil.IsZero() && l.deps.Now().Before(l.scheduleNothingUntil)
}

func (l *Loop) pollInterval() time.Duration {
	return 1 * time.Second
}

func hasActiveTicket(brief mise.Brief, target string) bool {
	target = strings.TrimSpace(target)
	if target == "" {
		return false
	}
	for _, ticket := range brief.Tickets {
		if ticket.Target != target {
			continue
		}
		switch ticket.Status {
		case "active", "blocked":
			return true
		}
	}
	return false
}

func isWorktreeAlreadyExistsError(err error) bool {
	if err == nil {
		return false
	}
	text := strings.ToLower(err.Error())
	return strings.Contains(text, "worktree") && strings.Contains(text, "already exists at")
}

// worktreeResumeContext checks if a worktree has commits ahead of main.
// Returns a resume hint for the agent prompt, or empty string if the
// worktree is fresh.
func worktreeResumeContext(worktreePath, name string) string {
	out, err := exec.Command("git", "-C", worktreePath, "log", "main..HEAD", "--oneline").Output()
	if err != nil {
		return ""
	}
	lines := strings.TrimSpace(string(out))
	if lines == "" {
		return ""
	}
	commits := strings.Split(lines, "\n")
	return fmt.Sprintf(
		"You are resuming work in worktree %q which has %d prior commit(s):\n%s\n\nReview what was done and continue with the remaining work.",
		name, len(commits), lines,
	)
}
