package mise

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/event"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/tracker"
)

type Builder struct {
	projectDir  string
	runtimeDir  string
	config      config.Config
	tracker     tracker.Tracker
	now         func() time.Time
	TaskTypes   []TaskTypeSummary
	lastContent []byte // JSON sans GeneratedAt for change detection
	// lastBacklog is the last backlog the tracker returned; nil until the
	// first successful read.
	lastBacklog []tracker.Issue
}

// NewBuilder returns a builder that reads the backlog from tr.
func NewBuilder(projectDir string, cfg config.Config, tr tracker.Tracker) *Builder {
	projectDir = strings.TrimSpace(projectDir)
	return &Builder{
		projectDir: projectDir,
		runtimeDir: paths.New(projectDir).State,
		config:     cfg,
		tracker:    tr,
		now:        time.Now,
	}
}

func (b *Builder) Build(ctx context.Context, activeSummary ActiveSummary, recentHistory []HistoryItem) (Brief, []string, bool, error) {
	warnings := make([]string, 0)

	backlog, warning, err := b.readBacklog(ctx)
	if err != nil {
		return Brief{}, warnings, false, err
	}
	if warning != "" {
		// Returned, not stored in the brief: the error text changes on each
		// attempt, and mise content changes would reschedule every cycle.
		warnings = append(warnings, warning)
	}

	tickets, err := b.readTickets()
	if err != nil {
		return Brief{}, warnings, false, err
	}

	if activeSummary.ByTaskKey == nil {
		activeSummary.ByTaskKey = map[string]int{}
	}
	if activeSummary.ByStatus == nil {
		activeSummary.ByStatus = map[string]int{}
	}
	if activeSummary.ByRuntime == nil {
		activeSummary.ByRuntime = map[string]int{}
	}
	if recentHistory == nil {
		recentHistory = []HistoryItem{}
	}

	resources := ResourceSnapshot{
		MaxConcurrency: b.config.Concurrency.MaxConcurrency,
		Active:         activeSummary.Total,
	}
	resources.Available = resources.MaxConcurrency - resources.Active
	if resources.Available < 0 {
		resources.Available = 0
	}

	routing := RoutingSnapshot{
		Defaults:          routingPolicyFromModelPolicy(b.config.Routing.Defaults),
		AvailableRuntimes: b.config.AvailableRuntimes(),
	}

	recentEvents := readRecentEvents(b.runtimeDir)

	brief := Brief{
		GeneratedAt:   b.now().UTC(),
		Backlog:       backlog,
		ActiveSummary: activeSummary,
		Tickets:       tickets,
		Resources:     resources,
		RecentHistory: recentHistory,
		RecentEvents:  recentEvents,
		Routing:       routing,
		TaskTypes:     b.TaskTypes,
		Warnings:      []string{},
	}

	// Only write when content actually changed (ignore GeneratedAt).
	cmp := brief
	cmp.GeneratedAt = time.Time{}
	content, err := json.Marshal(cmp)
	if err != nil {
		return Brief{}, warnings, false, fmt.Errorf("encode mise json for comparison: %w", err)
	}
	changed := !bytes.Equal(content, b.lastContent)
	if changed {
		if err := writeBriefAtomic(filepath.Join(b.runtimeDir, "mise.json"), brief); err != nil {
			return Brief{}, warnings, false, err
		}
		b.lastContent = content
	}
	return brief, warnings, changed, nil
}

// readBacklog returns the tracker's open issues. When the tracker can't be
// read, it returns the last known backlog (from this process, else from the
// previous mise.json) and a warning, so a tracker outage or rate limit never
// stops the cycle. Rejected credentials stay an error: retrying can't fix
// them.
func (b *Builder) readBacklog(ctx context.Context) ([]tracker.Issue, string, error) {
	issues, err := b.tracker.ListEligible(ctx)
	if err == nil {
		b.lastBacklog = openIssues(issues)
		return b.lastBacklog, "", nil
	}
	if errors.Is(err, tracker.ErrUnauthorized) || ctx.Err() != nil {
		return nil, "", fmt.Errorf("list tracker issues: %w", err)
	}
	if b.lastBacklog == nil {
		b.lastBacklog = b.readPreviousBacklog()
	}
	return b.lastBacklog, fmt.Sprintf("tracker unavailable: %v; using last known backlog", err), nil
}

// readPreviousBacklog returns the backlog in the mise.json an earlier run
// wrote, or an empty backlog when there is none to read.
func (b *Builder) readPreviousBacklog() []tracker.Issue {
	data, err := os.ReadFile(filepath.Join(b.runtimeDir, "mise.json"))
	if err != nil {
		return []tracker.Issue{}
	}
	var previous struct {
		Backlog []tracker.Issue `json:"backlog"`
	}
	if err := json.Unmarshal(data, &previous); err != nil || previous.Backlog == nil {
		return []tracker.Issue{}
	}
	return previous.Backlog
}

func routingPolicyFromModelPolicy(policy config.ModelPolicy) RoutingPolicy {
	return RoutingPolicy{
		Provider: policy.Provider,
		Model:    policy.Model,
	}
}

// openIssues drops done and cancelled issues.
func openIssues(issues []tracker.Issue) []tracker.Issue {
	open := make([]tracker.Issue, 0, len(issues))
	for _, issue := range issues {
		if issue.State.Terminal() {
			continue
		}
		open = append(open, issue)
	}
	return open
}

func (b *Builder) readTickets() ([]event.Ticket, error) {
	path := filepath.Join(b.runtimeDir, "tickets.json")
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return []event.Ticket{}, nil
		}
		return nil, fmt.Errorf("read tickets.json: %w", err)
	}
	var tickets []event.Ticket
	if err := json.Unmarshal(data, &tickets); err != nil {
		return nil, fmt.Errorf("parse tickets.json: %w", err)
	}
	if tickets == nil {
		return []event.Ticket{}, nil
	}
	return tickets, nil
}

const maxRecentEvents = 50

// readRecentEvents reads loop-events.ndjson and returns events after the last
// schedule.completed watermark. Returns an empty slice on any error.
func readRecentEvents(runtimeDir string) []RecentEvent {
	path := filepath.Join(runtimeDir, "loop-events.ndjson")
	f, err := os.Open(path)
	if err != nil {
		return []RecentEvent{}
	}
	defer f.Close()

	// Minimal struct for unmarshalling NDJSON lines — no import cycle.
	type ndjsonLine struct {
		Seq     uint64          `json:"seq"`
		Type    string          `json:"type"`
		At      time.Time       `json:"at"`
		Payload json.RawMessage `json:"payload,omitempty"`
	}

	var lines []ndjsonLine
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		raw := strings.TrimSpace(scanner.Text())
		if raw == "" {
			continue
		}
		var line ndjsonLine
		if err := json.Unmarshal([]byte(raw), &line); err != nil {
			continue
		}
		lines = append(lines, line)
	}

	// Find watermark: seq of the last schedule.completed event.
	var watermark uint64
	for _, line := range lines {
		if line.Type == "schedule.completed" && line.Seq > watermark {
			watermark = line.Seq
		}
	}

	// Collect events after watermark.
	var result []RecentEvent
	for _, line := range lines {
		if line.Seq <= watermark {
			continue
		}
		result = append(result, RecentEvent{
			Type:    line.Type,
			Seq:     line.Seq,
			At:      line.At,
			Summary: eventSummary(line.Type, line.Payload),
		})
	}

	// Cap at most recent.
	if len(result) > maxRecentEvents {
		result = result[len(result)-maxRecentEvents:]
	}
	return result
}

// eventSummary derives a human-readable summary from the event type and payload.
func eventSummary(eventType string, payload json.RawMessage) string {
	var fields map[string]json.RawMessage
	if len(payload) > 0 {
		_ = json.Unmarshal(payload, &fields)
	}

	getString := func(key string) string {
		raw, ok := fields[key]
		if !ok {
			return ""
		}
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return ""
		}
		return s
	}
	getNestedString := func(parent string, key string) string {
		raw, ok := fields[parent]
		if !ok {
			return ""
		}
		var nested map[string]json.RawMessage
		if err := json.Unmarshal(raw, &nested); err != nil {
			return ""
		}
		value, ok := nested[key]
		if !ok {
			return ""
		}
		var s string
		if err := json.Unmarshal(value, &s); err != nil {
			return ""
		}
		return s
	}

	orderID := getString("order_id")
	reason := getString("reason")
	owner := getNestedString("failure", "owner")
	failureClass := getNestedString("failure", "class")
	prefix := ""
	if owner != "" && failureClass == "agent_mistake" {
		prefix = "[" + owner + "] "
	}

	switch eventType {
	case "stage.completed":
		taskKey := getString("task_key")
		if taskKey != "" {
			return taskKey + " stage completed for " + orderID
		}
		return "stage completed for " + orderID
	case "stage.failed":
		if reason != "" {
			return prefix + "stage failed for " + orderID + ": " + reason
		}
		return prefix + "stage failed for " + orderID
	case "order.completed":
		return "order " + orderID + " completed"
	case "order.failed":
		if reason != "" {
			return prefix + "order " + orderID + " failed: " + reason
		}
		return prefix + "order " + orderID + " failed"
	case "promotion.failed":
		if reason != "" {
			return prefix + "orders-next rejected: " + reason
		}
		return prefix + "orders-next rejected"
	case "order.dropped":
		return "order " + orderID + " dropped"
	case "order.requeued":
		return "order " + orderID + " requeued"
	case "registry.rebuilt":
		return "skill registry rebuilt"
	case "sync.degraded":
		if reason != "" {
			return "sync degraded: " + reason
		}
		return "sync degraded"
	case "bootstrap.completed":
		return "bootstrap completed"
	case "bootstrap.exhausted":
		return "bootstrap exhausted"
	default:
		return eventType
	}
}
