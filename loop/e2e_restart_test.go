package loop

import (
	"context"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/dispatcher"
	"github.com/angelocarasig/polaris/internal/procx"
	"github.com/angelocarasig/polaris/internal/state"
	loopruntime "github.com/angelocarasig/polaris/runtime"
	"github.com/angelocarasig/polaris/skill"
)

// restartFakeClaude is Claude Code's stream-json mode in miniature: an
// init, then a turn for each message, until its input ends. It records its
// PID by session. A session with no order, the scheduler, ends after its
// first turn.
const restartFakeClaude = `#!/bin/sh
echo $$ > "$FAKE_CLAUDE_PIDS/$POLARIS_SESSION_ID"
echo '{"type":"system","subtype":"init","session_id":"fake-'"$POLARIS_SESSION_ID"'"}'
n=0
while IFS= read -r line; do
  n=$((n+1))
  printf '{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"turn %d"}]}}\n' "$n"
  echo '{"type":"result","subtype":"success","total_cost_usd":0.01}'
  if [ -z "$POLARIS_ORDER_ID" ]; then exit 0; fi
done
`

// hostedSessions are the sessions of the loops a test starts on one
// project: real session hosts running restartFakeClaude. It keeps each
// session's request, so the test can act as its agent across restarts.
type hostedSessions struct {
	w      *e2eWorld
	claude string
	pids   string

	mu   sync.Mutex
	ids  []string
	reqs map[string]loopruntime.DispatchRequest
}

func newHostedSessions(t *testing.T, w *e2eWorld) *hostedSessions {
	t.Helper()
	h := &hostedSessions{w: w, claude: t.TempDir(), pids: t.TempDir(), reqs: map[string]loopruntime.DispatchRequest{}}
	if err := os.WriteFile(filepath.Join(h.claude, "claude"), []byte(restartFakeClaude), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_CLAUDE_PIDS", h.pids)
	// The sessions outlive every loop by design: kill them, through their
	// hosts' process groups, before their directories go.
	t.Cleanup(func() {
		for _, id := range h.sessionIDs() {
			if host, err := procx.ReadIdentity(h.path(id, "process.json")); err == nil {
				host.ForceKill()
			}
		}
	})
	return h
}

// runtime is a process runtime for a new loop, as `polaris start` makes.
func (h *hostedSessions) runtime() loopruntime.Runtime {
	d := dispatcher.NewProcessDispatcher(dispatcher.ProcessDispatcherConfig{
		ProjectDir:      h.w.project,
		RuntimeDir:      h.w.layout.State,
		PolarisBin:      h.w.bin,
		SkillResolver:   skill.Resolver{SearchPaths: h.w.cfg.Skills.Paths},
		RuntimeKind:     "process",
		ProviderConfigs: dispatcher.ProviderConfigs{Claude: dispatcher.ProviderConfig{Path: h.claude}},
	})
	return &hostedRuntime{Runtime: loopruntime.NewProcessRuntime(d, h.w.layout.State), sessions: h}
}

func (h *hostedSessions) sessionIDs() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.ids...)
}

func (h *hostedSessions) path(id, name string) string {
	return filepath.Join(h.w.layout.State, "sessions", id, name)
}

// find waits for the loop to dispatch a session matching, and returns it
// for the test to act as.
func (h *hostedSessions) find(what string, match func(loopruntime.DispatchRequest) bool) *e2eSession {
	h.w.t.Helper()
	var found *e2eSession
	h.w.until(what+" dispatched", func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		for i := len(h.ids) - 1; i >= 0; i-- {
			if req := h.reqs[h.ids[i]]; match(req) {
				found = &e2eSession{req: req, id: h.ids[i]}
				return true
			}
		}
		return false
	})
	return found
}

// events is session s's events.ndjson.
func (h *hostedSessions) events(s *e2eSession) string {
	data, _ := os.ReadFile(h.path(s.id, "events.ndjson"))
	return string(data)
}

// awaitTurn cycles until session s has logged its turn n.
func (h *hostedSessions) awaitTurn(s *e2eSession, n int) {
	h.w.t.Helper()
	turn := "turn " + strconv.Itoa(n)
	h.w.until(s.who()+"'s "+turn, func() bool { return strings.Contains(h.events(s), turn) })
}

// agentPID is the PID of session s's agent, the fake claude.
func (h *hostedSessions) agentPID(s *e2eSession) int {
	h.w.t.Helper()
	data, err := os.ReadFile(filepath.Join(h.pids, s.id))
	if err != nil {
		h.w.t.Fatalf("%s's agent PID: %v", s.who(), err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		h.w.t.Fatalf("%s's agent PID %q: %v", s.who(), data, err)
	}
	return pid
}

// endInput ends session s's input, as its agent finishing would: the host
// closes the fake claude's stdin and it exits cleanly.
func (h *hostedSessions) endInput(s *e2eSession) {
	h.w.t.Helper()
	if err := os.WriteFile(h.path(s.id, "stdin.eof"), nil, 0o644); err != nil {
		h.w.t.Fatal(err)
	}
}

// hostedRuntime records the sessions a process runtime dispatches.
type hostedRuntime struct {
	loopruntime.Runtime
	sessions *hostedSessions
}

func (r *hostedRuntime) Dispatch(ctx context.Context, req loopruntime.DispatchRequest) (loopruntime.SessionHandle, error) {
	handle, err := r.Runtime.Dispatch(ctx, req)
	if err == nil {
		r.sessions.mu.Lock()
		r.sessions.ids = append(r.sessions.ids, handle.ID())
		r.sessions.reqs[handle.ID()] = req
		r.sessions.mu.Unlock()
	}
	return handle, err
}

func (r *hostedRuntime) Reattach(ctx context.Context, sessionID string) (loopruntime.SessionHandle, error) {
	return r.Runtime.(loopruntime.Reattacher).Reattach(ctx, sessionID)
}

// stop stops the loop as `polaris start` does on Ctrl-C.
func (w *e2eWorld) stop() {
	w.t.Helper()
	w.loop.shutdownAndDrain()
}

// startLoop starts a new loop on the project, as `polaris start` does,
// running its startup and first cycle.
func (w *e2eWorld) startLoop(rt loopruntime.Runtime) {
	w.t.Helper()
	w.loop = w.newLoop(rt)
	if err := w.loop.startup(context.Background()); err != nil {
		w.t.Fatalf("startup: %v", err)
	}
	w.cycle()
}

// TestRestartKeepsSessionsRunning is restarting `polaris start` with an
// order's driver and one of its agents running: stopping the loop leaves
// both agents running; the next loop reattaches to them, so their feeds,
// steering and completion carry on with no event logged twice, and an
// agent that ended while no loop ran completes on startup.
func TestRestartKeepsSessionsRunning(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("the fake claude is a shell script")
	}
	w := newE2EProject(t)
	hosted := newHostedSessions(t, w)
	w.startLoop(hosted.runtime())
	next := `{"orders":[{"id":"1","title":"Pinch to zoom in the reader","rationale":"Readers zoom panels.","stages":[{"do":"drive"}]}]}`
	if err := os.WriteFile(filepath.Join(w.layout.State, "orders-next.json"), []byte(next), 0o644); err != nil {
		t.Fatal(err)
	}
	driver := hosted.find("order 1's driver", func(req loopruntime.DispatchRequest) bool {
		return req.Skill == "drive" && req.EnvVars["POLARIS_ORDER_ID"] == "1"
	})
	gathererID := w.spawn(driver, "--role", "gatherer", "--skill", "gather", "--model", "claude-opus-5-5",
		"--effort", "medium", "--goal", "Map how the reader zooms")
	gatherer := hosted.find("the gatherer", func(req loopruntime.DispatchRequest) bool {
		return req.EnvVars["POLARIS_AGENT_ID"] == gathererID
	})
	hosted.awaitTurn(driver, 1)
	hosted.awaitTurn(gatherer, 1)
	attempts := len(w.loop.canonical.Orders["1"].Stages[0].Attempts)

	// 1. Polaris stops. Both agents run on.
	w.stop()
	sessions := []*e2eSession{driver, gatherer}
	logged := map[string]string{}
	for _, s := range sessions {
		logged[s.id] = hosted.events(s)
	}
	time.Sleep(300 * time.Millisecond)
	for _, s := range sessions {
		if !procx.IsPIDAlive(hosted.agentPID(s)) {
			t.Fatalf("%s's agent died when polaris stopped", s.who())
		}
		host, err := procx.ReadIdentity(hosted.path(s.id, "process.json"))
		if err != nil || !host.Live() {
			t.Fatalf("%s's session host is gone after polaris stopped (%v)", s.who(), err)
		}
	}

	// 2. Polaris starts again and reattaches: the driver is its order's
	// cook on the same stage attempt, the gatherer its agent's session.
	w.startLoop(hosted.runtime())
	if cook := w.loop.cooks.activeCooksByOrder["1"]; cook == nil || cook.session.ID() != driver.id || cook.stageIndex != 0 {
		t.Fatalf("order 1's cook after the restart = %+v, want the driver's session %s", cook, driver.id)
	}
	ref := state.AgentRef{OrderID: "1", AgentID: gathererID}
	if handle := w.loop.agents.handles[ref]; handle == nil || handle.session.ID() != gatherer.id {
		t.Fatalf("the gatherer's session after the restart = %+v, want %s", handle, gatherer.id)
	}
	stage := w.loop.canonical.Orders["1"].Stages[0]
	if stage.Status != state.StageRunning || len(stage.Attempts) != attempts || stage.Attempts[attempts-1].SessionID != driver.id {
		t.Fatalf("order 1's drive stage after the restart = %s with attempts %+v; want it still running its first attempt", stage.Status, stage.Attempts)
	}
	if a := w.agent("1", gathererID); a.Status != state.AgentRunning || a.SessionID != gatherer.id {
		t.Fatalf("the gatherer after the restart = %s on %s, want running on %s", a.Status, a.SessionID, gatherer.id)
	}

	// 3. Steering reaches both, and their feeds carry on where they were,
	// with nothing logged twice.
	w.control(ControlCommand{Action: "steer", Target: "1", Prompt: "Keep going."})
	w.run(driver, "agent", "steer", gathererID, "Look at the gestures too.")
	hosted.awaitTurn(driver, 2)
	hosted.awaitTurn(gatherer, 2)
	for _, s := range sessions {
		events := hosted.events(s)
		if !strings.HasPrefix(events, logged[s.id]) {
			t.Fatalf("%s's events.ndjson was rewritten across the restart:\nbefore:\n%s\nafter:\n%s", s.who(), logged[s.id], events)
		}
		for _, once := range []string{`"type":"spawned"`, "prompt_injected", `"summary":"turn 1"`, `"summary":"turn 2"`} {
			if n := strings.Count(events, once); n != 1 {
				t.Errorf("%s logged %s %d times across the restart, want once:\n%s", s.who(), once, n, events)
			}
		}
	}

	// 4. The gatherer reports, and its agent ends while Polaris is down:
	// the next loop completes it.
	w.report(gatherer, "# Gather\n\n- Zoom lives in app/reader.go.\n")
	w.stop()
	hosted.endInput(gatherer)
	w.until("the gatherer's host to record its exit", func() bool {
		_, err := os.Stat(hosted.path(gatherer.id, "exit.json"))
		return err == nil
	})
	w.startLoop(hosted.runtime())
	w.awaitAgent("1", gathererID, state.AgentDone)

	// 5. The driver finishes with Polaris running: its stage completes and
	// the order completes.
	w.run(driver, "proof", "add", w.scratchFile("zoomed.png", onePixelPNG), "--kind", "screenshot", "--title", "Zoomed to 200%")
	w.run(driver, "order", "ready")
	hosted.endInput(driver)
	w.until("order 1 to complete", func() bool {
		return w.loop.canonical.Orders["1"].Status == state.OrderCompleted
	})
	stage = w.loop.canonical.Orders["1"].Stages[0]
	if stage.Status != state.StageCompleted || len(stage.Attempts) != attempts {
		t.Fatalf("order 1's drive stage = %s with attempts %+v; want its one attempt completed", stage.Status, stage.Attempts)
	}
	for _, s := range sessions {
		if events := hosted.events(s); strings.Count(events, `"type":"spawned"`) != 1 {
			t.Errorf("%s logged its start %d times", s.who(), strings.Count(events, `"type":"spawned"`))
		}
	}
}
