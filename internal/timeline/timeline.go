// Package timeline builds Polaris's own account of an order from what the
// runtime directory records: canonical state, each session's directory,
// the control acks, the loop's events and records, and the order's log.
// It is the evidence a chronicler reflects on: who ran, for how long and
// at what cost, what failed, what was steered, restarted or waited on, and
// where nothing happened at all.
package timeline

import (
	"time"
)

// GapThreshold is the shortest stretch with no recorded activity that the
// timeline reports as a gap.
const GapThreshold = 5 * time.Minute

// Timeline is an order's account. Its JSON is stable: fields are added,
// never renamed.
type Timeline struct {
	OrderID string    `json:"order_id"`
	Title   string    `json:"title"`
	Status  string    `json:"status"`
	Branch  string    `json:"branch"`
	BaseSHA string    `json:"base_sha"`
	HeadSHA string    `json:"head_sha"`
	PR      int       `json:"pr"`
	Start   time.Time `json:"start"`
	End     time.Time `json:"end"`
	// WallSeconds is End - Start.
	WallSeconds int     `json:"wall_seconds"`
	CostUSD     float64 `json:"cost_usd"`

	CostByRole   []RoleCost      `json:"cost_by_role"`
	Agents       []Agent         `json:"agents"`
	Stages       []Stage         `json:"stages"`
	Failures     []Failure       `json:"failures"`
	Steers       []Steer         `json:"steers"`
	Restarts     []Restart       `json:"restarts"`
	Gaps         []Gap           `json:"gaps"`
	Leases       []Lease         `json:"leases"`
	Denials      []Denial        `json:"denials"`
	Verification []Run           `json:"verification"`
	Effects      []EffectFailure `json:"effect_failures"`
	Warnings     []Warning       `json:"warnings"`
	LoopEvents   []LoopEvent     `json:"loop_events"`

	// Breaches are the tool calls the pre-tool-use hook refuses, read
	// from every recorded session and the hook's own denials, the /tmp
	// writes, and source files left in agent folders.
	Breaches []Breach `json:"breaches"`
	// Totals are the test totals the sessions' outputs and the log's
	// acceptances show; TotalChanges the changes between accepted totals.
	Totals       []Total       `json:"verification_totals"`
	TotalChanges []TotalChange `json:"total_changes"`
	// Timeouts are tool calls the provider's time limit cut off; Sleeps
	// each holder's waits by sleep; Holds the leases held over
	// LongHold.
	Timeouts []Timeout `json:"timeouts"`
	Sleeps   []Sleep   `json:"sleeps"`
	Holds    []Hold    `json:"long_holds"`
	// Interruptions are sessions a steer ended within seconds and
	// sessions that ran no turn.
	Interruptions []Interruption `json:"interruptions"`
	// Stalls are the driver's stall flags for an agent that was inside a
	// tool call at the time.
	Stalls []Stall `json:"false_stalls"`
	// Findings list every problem above, each with an ID the chronicler's
	// report must name.
	Findings []Finding `json:"findings"`
	// LogLines counts the order's log.md entries; the log itself is read
	// as it is.
	LogLines int `json:"log_lines"`
}

// RoleCost sums a role's agents (a stage's sessions count under
// "driver" for the drive stage, "stage:<task>" otherwise).
type RoleCost struct {
	Role          string  `json:"role"`
	Agents        int     `json:"agents"`
	Sessions      int     `json:"sessions"`
	CostUSD       float64 `json:"cost_usd"`
	ActiveSeconds int     `json:"active_seconds"`
	IdleSeconds   int     `json:"idle_seconds"`
}

// Agent is one role agent of the order.
type Agent struct {
	ID        string `json:"id"`
	Role      string `json:"role"`
	Model     string `json:"model"`
	Effort    string `json:"effort"`
	Status    string `json:"status"`
	SpawnedBy string `json:"spawned_by"`
	Branch    string `json:"branch"`
	Discarded bool   `json:"discarded"`
	// Report is whether the agent's report is registered (ReportPath) and
	// on disk.
	Report     bool   `json:"report"`
	ReportPath string `json:"report_path"`
	Sessions   int    `json:"sessions"`
	// Resumes, Reopens and Retries count the sessions after the first by
	// why they started: the last one ended without a report; it finished
	// and was reopened; it failed or was stopped and was asked for again.
	Resumes     int       `json:"resumes"`
	Reopens     int       `json:"reopens"`
	Retries     int       `json:"retries"`
	RequestedAt time.Time `json:"requested_at"`
	Start       time.Time `json:"start"`
	End         time.Time `json:"end"`
	// WallSeconds is End - Start; ActiveSeconds the part its sessions were
	// working; IdleSeconds the rest: waiting on watches, sleeps, leases
	// and jobs, between turns, and between sessions.
	WallSeconds   int       `json:"wall_seconds"`
	ActiveSeconds int       `json:"active_seconds"`
	IdleSeconds   int       `json:"idle_seconds"`
	CostUSD       float64   `json:"cost_usd"`
	Ended         string    `json:"ended"`
	Attempts      []Session `json:"attempts"`
}

// Session is one session of an agent or a stage.
type Session struct {
	SessionID string `json:"session_id"`
	// Kind is why it started: first, resume, reopen or retry.
	Kind          string    `json:"kind"`
	Status        string    `json:"status"`
	Model         string    `json:"model"`
	Start         time.Time `json:"start"`
	End           time.Time `json:"end"`
	WallSeconds   int       `json:"wall_seconds"`
	ActiveSeconds int       `json:"active_seconds"`
	IdleSeconds   int       `json:"idle_seconds"`
	CostUSD       float64   `json:"cost_usd"`
	Events        int       `json:"events"`
	Error         string    `json:"error"`
	Reason        string    `json:"reason"`
	// Recorded is whether the session's directory was found.
	Recorded bool `json:"recorded"`
}

// Stage is one stage of the order's pipeline.
type Stage struct {
	Index    int       `json:"index"`
	TaskKey  string    `json:"task_key"`
	Kind     string    `json:"kind"`
	Status   string    `json:"status"`
	Attempts []Session `json:"attempts"`
}

// Failure is something that went wrong: a session that failed or was
// cancelled, or a command the loop refused.
type Failure struct {
	At        time.Time `json:"at"`
	Who       string    `json:"who"`
	SessionID string    `json:"session_id"`
	What      string    `json:"what"`
}

// Steer is a message sent to an agent or the driver, or a reopen.
type Steer struct {
	At      time.Time `json:"at"`
	Target  string    `json:"target"`
	By      string    `json:"by"`
	Message string    `json:"message"`
	// Outcome is "steered", "reopened", or the loop's refusal.
	Outcome string `json:"outcome"`
}

// Restart is a session the loop followed again after Polaris restarted, or
// one a restart ended.
type Restart struct {
	At        time.Time `json:"at"`
	Holder    string    `json:"holder"`
	SessionID string    `json:"session_id"`
	What      string    `json:"what"`
}

// Gap is a stretch of at least GapThreshold with no recorded activity.
type Gap struct {
	Start   time.Time `json:"start"`
	End     time.Time `json:"end"`
	Seconds int       `json:"seconds"`
	// InFlight are the sessions that were open across the gap, each with
	// the last thing it did before it: "nothing running" when none.
	InFlight []string `json:"in_flight"`
}

// Lease is a simulator lease the order's agents or stages held or waited
// for.
type Lease struct {
	LeaseID     string    `json:"lease_id"`
	Holder      string    `json:"holder"`
	Status      string    `json:"status"`
	RequestedAt time.Time `json:"requested_at"`
	GrantedAt   time.Time `json:"granted_at"`
	ReleasedAt  time.Time `json:"released_at"`
	// WaitSeconds is how long it waited for a slot: until granted, or
	// until the timeline's end while it still waits.
	WaitSeconds int `json:"wait_seconds"`
	// EndedWithoutGrant is a queued request that expired or was released
	// before it got a simulator.
	EndedWithoutGrant bool `json:"ended_without_grant"`
}

// Breach is a tool call that breaks a role, worktree, simulator or /tmp
// rule, or a source file left in an agent's folder.
type Breach struct {
	At        time.Time `json:"at"`
	Who       string    `json:"who"`
	Role      string    `json:"role"`
	SessionID string    `json:"session_id"`
	Tool      string    `json:"tool"`
	// Rule is source-write, git-worktree, simulator or new-markdown (the
	// hook's rules), tmp (a write under /tmp) or agent-dir-source (a
	// source file in the agent's folder).
	Rule    string `json:"rule"`
	Target  string `json:"target"`
	Command string `json:"command"`
	// Refused is whether the hook refused it; false means it went through.
	Refused bool `json:"refused"`
	// Source is where it was found: hook (enforce.ndjson), replay (the
	// session's recorded calls through the hook's rules) or agent-dir.
	Source string `json:"source"`
}

// Total is a test total a session's output or an acceptance in the log
// shows.
type Total struct {
	At        time.Time `json:"at"`
	Who       string    `json:"who"`
	SessionID string    `json:"session_id"`
	// Source is session or log; Accepted marks the log's acceptances.
	Source   string `json:"source"`
	Accepted bool   `json:"accepted"`
	Passed   int    `json:"passed"`
	Failed   int    `json:"failed"`
	Text     string `json:"text"`
}

// TotalChange is a change between consecutive accepted totals.
type TotalChange struct {
	At   time.Time `json:"at"`
	Who  string    `json:"who"`
	From int       `json:"from"`
	To   int       `json:"to"`
	// Explanation is the log text that accounts for it, "" when none
	// does.
	Explanation string `json:"explanation"`
}

// Timeout is a tool call the provider's time limit cut off.
type Timeout struct {
	At        time.Time `json:"at"`
	Who       string    `json:"who"`
	SessionID string    `json:"session_id"`
	Command   string    `json:"command"`
	Seconds   int       `json:"seconds"`
	What      string    `json:"what"`
}

// Sleep is a holder's waiting by `sleep N` with N of at least a minute.
type Sleep struct {
	Who     string `json:"who"`
	Count   int    `json:"count"`
	Seconds int    `json:"seconds"`
	Longest int    `json:"longest"`
}

// Hold is a simulator lease held over LongHold, and what its holder did
// meanwhile.
type Hold struct {
	LeaseID string    `json:"lease_id"`
	Holder  string    `json:"holder"`
	From    time.Time `json:"from"`
	To      time.Time `json:"to"`
	Seconds int       `json:"seconds"`
	// Calls are the holder's tool calls in the hold; SleepSeconds what
	// its sleeps asked for, WaitSeconds the time inside waiting calls.
	Calls        int `json:"calls"`
	SleepSeconds int `json:"sleep_seconds"`
	WaitSeconds  int `json:"wait_seconds"`
}

// Interruption is a session that ended unexpectedly: right after a steer,
// or without running a turn.
type Interruption struct {
	At        time.Time `json:"at"`
	Who       string    `json:"who"`
	SessionID string    `json:"session_id"`
	What      string    `json:"what"`
}

// Stall is the driver's watch calling an agent stalled while the agent was
// inside a tool call.
type Stall struct {
	At    time.Time `json:"at"`
	Agent string    `json:"agent"`
	// IdleSeconds is what the watch reported; RunningSeconds how long the
	// tool call had run, and Heartbeat whether the provider still sent
	// progress for it.
	IdleSeconds    int    `json:"idle_seconds"`
	Tool           string `json:"tool"`
	Command        string `json:"command"`
	RunningSeconds int    `json:"running_seconds"`
	Heartbeat      bool   `json:"heartbeat"`
}

// Finding is one problem the timeline found, for the chronicler to report
// or dismiss with a reason. IDs are stable for the same record.
type Finding struct {
	ID string `json:"id"`
	// Section is breaches, verification, waiting, runs, stalls or models.
	Section  string   `json:"section"`
	Summary  string   `json:"summary"`
	Evidence []string `json:"evidence"`
}

// Denial is a tool call the enforcement hooks refused.
type Denial struct {
	At        time.Time `json:"at"`
	Who       string    `json:"who"`
	SessionID string    `json:"session_id"`
	Tool      string    `json:"tool"`
	// Rule is the hook rule that refused it: source-write, git-worktree,
	// simulator or new-markdown.
	Rule   string `json:"rule"`
	Target string `json:"target"`
	Reason string `json:"reason"`
}

// Run is a verification command a session ran.
type Run struct {
	At      time.Time `json:"at"`
	Who     string    `json:"who"`
	Command string    `json:"command"`
}

// EffectFailure is an effect of the order's events that failed.
type EffectFailure struct {
	EffectID string    `json:"effect_id"`
	Type     string    `json:"type"`
	Status   string    `json:"status"`
	Attempts int       `json:"attempts"`
	Error    string    `json:"error"`
	At       time.Time `json:"at"`
}

// Warning is a warning the loop logged naming the order.
type Warning struct {
	At      time.Time         `json:"at"`
	Level   string            `json:"level"`
	Message string            `json:"message"`
	Attrs   map[string]string `json:"attrs"`
}

// LoopEvent is one of the loop's lifecycle events naming the order.
type LoopEvent struct {
	At     time.Time `json:"at"`
	Type   string    `json:"type"`
	Detail string    `json:"detail"`
}
