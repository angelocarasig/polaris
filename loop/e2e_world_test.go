package loop

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/internal/taskreg"
	"github.com/angelocarasig/polaris/mise"
	"github.com/angelocarasig/polaris/proof"
	loopruntime "github.com/angelocarasig/polaris/runtime"
	"github.com/angelocarasig/polaris/simulator"
	"github.com/angelocarasig/polaris/tracker/local"
	"github.com/angelocarasig/polaris/worktree"
)

// e2eWorld is one project with the real loop running on it.
type e2eWorld struct {
	t       *testing.T
	bin     string
	project string
	layout  paths.Layout
	loop    *Loop
	rt      *e2eRuntime
	gh      *fakeGitHub
	sims    *fakeSims
	scratch string

	cfg      config.Config
	registry taskreg.Registry
	tracker  *local.Tracker
}

const e2eTodos = `# Todos

<!-- next-id: 4 -->

## Backlog

1. [ ] Pinch to zoom in the reader #reader
2. [ ] Sort the library by last read #library
3. [ ] Show the login error #auth
`

// newE2EWorld makes a git project with an origin, the shared skills
// library, the local tracker holding three tickets and an iOS proof setup
// with two simulators, and starts a loop on it whose sessions the test
// plays.
func newE2EWorld(t *testing.T) *e2eWorld {
	t.Helper()
	w := newE2EProject(t)
	w.rt = &e2eRuntime{}
	w.loop = w.newLoop(w.rt)
	return w
}

// newE2EProject makes newE2EWorld's project, with no loop on it yet.
func newE2EProject(t *testing.T) *e2eWorld {
	t.Helper()
	bin := buildPolaris(t)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	library, err := filepath.Abs(filepath.Join("..", "library", "skills"))
	if err != nil {
		t.Fatal(err)
	}
	w := &e2eWorld{t: t, bin: bin, project: filepath.Join(base, "app"), scratch: filepath.Join(base, "scratch")}
	w.layout = paths.New(w.project)
	origin := filepath.Join(base, "origin.git")
	for _, dir := range []string{w.project, origin, w.scratch} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	e2eGit(t, origin, "init", "-q", "--bare", "-b", "main")
	e2eGit(t, w.project, "init", "-q", "-b", "main")
	writeIn(t, w.project, "app/reader.go", "package app\n\nfunc ZoomLevel() int { return 1 }\n")
	writeIn(t, w.project, "README.md", "# App\n")
	writeIn(t, w.project, "Demos/ScreenMap/screens.json", `{"start":"login","screens":[{"id":"login"}]}`+"\n")
	writeIn(t, w.project, ".polaris/.gitignore", "state/\nworktrees/\n")
	writeIn(t, w.project, ".polaris/config.toml", fmt.Sprintf(`mode = "auto"

[skills]
paths = [%q]

[proof.ios]
project = "App.xcodeproj"
scheme = "App"
golden_simulator = "Golden"
signing = "adhoc"
simulators = 2
`, library))
	writeIn(t, w.project, ".polaris/todos.md", e2eTodos)
	e2eGit(t, w.project, "add", ".")
	e2eGit(t, w.project, "commit", "-q", "-m", "chore: start the app")
	e2eGit(t, w.project, "remote", "add", "origin", origin)
	e2eGit(t, w.project, "push", "-q", "origin", "main")
	if err := os.MkdirAll(w.layout.State, 0o755); err != nil {
		t.Fatal(err)
	}

	w.cfg, _, err = config.Load(w.layout.Config)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	w.registry, err = discoverRegistry(w.project, w.cfg)
	if err != nil {
		t.Fatalf("discover skills: %v", err)
	}
	w.tracker = local.New(w.layout)
	w.gh = newFakeGitHub()
	w.sims = &fakeSims{devices: []simulator.Device{{Name: "Golden", UDID: "GOLDEN"}}}
	return w
}

// newLoop makes a loop on the project that runs its sessions on rt.
func (w *e2eWorld) newLoop(rt loopruntime.Runtime) *Loop {
	l := New(w.project, "polaris", w.cfg, Dependencies{
		GitHub:     w.gh,
		Runtimes:   map[string]loopruntime.Runtime{"process": rt},
		Worktree:   &worktree.App{Root: w.project, CmdPrefix: "polaris worktree", Quiet: true},
		Tracker:    w.tracker,
		Mise:       mise.NewBuilder(w.project, w.cfg, w.tracker),
		Monitor:    fakeMonitor{},
		Registry:   w.registry,
		Now:        time.Now,
		OrdersFile: filepath.Join(w.layout.State, "orders.json"),
		Simulators: w.sims,
	})
	w.t.Cleanup(l.Shutdown)
	return l
}

// cycle runs one loop cycle and the effects it starts.
func (w *e2eWorld) cycle() {
	w.t.Helper()
	if err := w.loop.Cycle(context.Background()); err != nil {
		w.t.Fatalf("cycle: %v", err)
	}
	runEffectsUntilIdle(w.t, w.loop)
}

// until cycles the loop until done holds, failing after a while.
func (w *e2eWorld) until(what string, done func() bool) {
	w.t.Helper()
	deadline := time.Now().Add(45 * time.Second)
	for !done() {
		if time.Now().After(deadline) {
			w.t.Fatalf("timed out waiting for %s", what)
		}
		w.cycle()
		time.Sleep(20 * time.Millisecond)
	}
}

// e2eCall is one polaris command an agent runs, in its own process.
type e2eCall struct {
	args     []string
	done     chan struct{}
	out, err string
	failed   error
}

// start runs polaris args as session s would: in its worktree, with its
// environment, and no other Polaris variable from the test's own.
func (w *e2eWorld) start(s *e2eSession, args ...string) *e2eCall {
	w.t.Helper()
	call := &e2eCall{args: args, done: make(chan struct{})}
	cmd := exec.Command(w.bin, args...)
	cmd.Dir = s.req.WorktreePath
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "POLARIS_") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	for k, v := range s.req.EnvVars {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	if _, ok := s.req.EnvVars["POLARIS_PROJECT_DIR"]; !ok {
		cmd.Env = append(cmd.Env, "POLARIS_PROJECT_DIR="+w.project)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Start(); err != nil {
		w.t.Fatalf("start polaris %v: %v", args, err)
	}
	go func() {
		call.failed = cmd.Wait()
		call.out, call.err = stdout.String(), stderr.String()
		close(call.done)
	}()
	// A test that fails while a call still runs (a sim acquire --wait,
	// say) must not leave it running: kill it, and wait for it, before
	// the temp dirs it works in go.
	w.t.Cleanup(func() {
		if !call.finished() {
			_ = cmd.Process.Kill()
			<-call.done
		}
	})
	return call
}

func (c *e2eCall) finished() bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

// wait cycles the loop until call ends, and returns its output and error.
func (w *e2eWorld) wait(call *e2eCall) (string, error) {
	w.t.Helper()
	w.until(fmt.Sprintf("polaris %s", strings.Join(call.args, " ")), call.finished)
	if call.failed != nil {
		return call.out, fmt.Errorf("%w: %s%s", call.failed, call.out, call.err)
	}
	return call.out, nil
}

// run runs polaris args as s and returns its output, failing on error.
func (w *e2eWorld) run(s *e2eSession, args ...string) string {
	w.t.Helper()
	out, err := w.wait(w.start(s, args...))
	if err != nil {
		w.t.Fatalf("polaris %s as %s: %v", strings.Join(args, " "), s.who(), err)
	}
	return out
}

// result decodes the ack JSON a control command printed into v.
func (w *e2eWorld) result(out string, v any) {
	w.t.Helper()
	var ack ControlAck
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &ack); err != nil {
		w.t.Fatalf("ack %q: %v", out, err)
	}
	if err := json.Unmarshal(ack.Result, v); err != nil {
		w.t.Fatalf("ack result %s: %v", ack.Result, err)
	}
}

// spawn has s spawn an agent and returns its ID.
func (w *e2eWorld) spawn(s *e2eSession, args ...string) string {
	w.t.Helper()
	var got struct {
		AgentID string `json:"agent_id"`
	}
	w.result(w.run(s, append([]string{"agent", "spawn"}, args...)...), &got)
	return got.AgentID
}

// who names the session for messages.
func (s *e2eSession) who() string {
	if id := s.env("POLARIS_AGENT_ID"); id != "" {
		return s.env("POLARIS_ORDER_ID") + "/" + id
	}
	if order := s.env("POLARIS_ORDER_ID"); order != "" {
		return order + "/driver"
	}
	return s.req.Skill
}

// session finds the newest session matching, waiting for the loop to
// dispatch it.
func (w *e2eWorld) session(what string, match func(*e2eSession) bool) *e2eSession {
	w.t.Helper()
	var found *e2eSession
	w.until(what+" dispatched", func() bool {
		sessions := w.rt.all()
		for i := len(sessions) - 1; i >= 0; i-- {
			if match(sessions[i]) && !sessions[i].ended() {
				found = sessions[i]
				return true
			}
		}
		return false
	})
	return found
}

// agentSession is order's agent id's live session.
func (w *e2eWorld) agentSession(order, id string) *e2eSession {
	w.t.Helper()
	return w.session(order+"/"+id, func(s *e2eSession) bool {
		return s.env("POLARIS_ORDER_ID") == order && s.env("POLARIS_AGENT_ID") == id
	})
}

// driver is order's live driver session.
func (w *e2eWorld) driver(order string) *e2eSession {
	w.t.Helper()
	return w.session(order+"'s driver", func(s *e2eSession) bool {
		return s.req.Skill == "drive" && s.env("POLARIS_ORDER_ID") == order
	})
}

// agent is order's agent id in canonical state.
func (w *e2eWorld) agent(order, id string) state.AgentNode {
	w.t.Helper()
	for _, a := range w.loop.canonical.Orders[order].Agents {
		if a.ID == id {
			return a
		}
	}
	w.t.Fatalf("no agent %s in order %s", id, order)
	return state.AgentNode{}
}

// awaitAgent cycles until order's agent id has status.
func (w *e2eWorld) awaitAgent(order, id string, status state.AgentStatus) {
	w.t.Helper()
	w.until(fmt.Sprintf("%s/%s %s", order, id, status), func() bool {
		for _, a := range w.loop.canonical.Orders[order].Agents {
			if a.ID == id {
				return a.Status == status
			}
		}
		return false
	})
}

// report has s write its report and send it.
func (w *e2eWorld) report(s *e2eSession, text string, extra ...string) {
	w.t.Helper()
	path := filepath.Join(w.scratch, strings.ReplaceAll(s.who(), "/", "-")+fmt.Sprintf("-%d.md", time.Now().UnixNano()))
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		w.t.Fatal(err)
	}
	w.run(s, append([]string{"agent", "report", "--summary", path}, extra...)...)
}

// finish ends agent session s cleanly and waits for the loop to mark its
// agent done.
func (w *e2eWorld) finish(s *e2eSession) {
	w.t.Helper()
	s.end("completed")
	w.awaitAgent(s.env("POLARIS_ORDER_ID"), s.env("POLARIS_AGENT_ID"), state.AgentDone)
}

// commit writes files in s's worktree and commits them there.
func (w *e2eWorld) commit(s *e2eSession, message string, files map[string]string) {
	w.t.Helper()
	for name, content := range files {
		writeIn(w.t, s.req.WorktreePath, name, content)
	}
	e2eGit(w.t, s.req.WorktreePath, "add", ".")
	e2eGit(w.t, s.req.WorktreePath, "commit", "-q", "-m", message)
}

// control sends cmd as the web UI does, through control.ndjson, and cycles
// until the loop answers it.
func (w *e2eWorld) control(cmd ControlCommand) ControlAck {
	w.t.Helper()
	type answer struct {
		ack ControlAck
		err error
	}
	got := make(chan answer, 1)
	go func() {
		ack, err := SendControl(context.Background(), w.layout.State, cmd, 30*time.Second)
		got <- answer{ack, err}
	}()
	var a answer
	w.until("the answer to "+cmd.Action, func() bool {
		select {
		case a = <-got:
			return true
		default:
			return false
		}
	})
	if a.err != nil || a.ack.Status != "ok" {
		w.t.Fatalf("%s: %+v, %v", cmd.Action, a.ack, a.err)
	}
	return a.ack
}

// leaseCount counts the simulator leases with status.
func (w *e2eWorld) leaseCount(status state.SimLeaseStatus) int {
	return len(w.leaseHolders(status))
}

// leaseHolders lists the holders of the leases with status, as
// order/agent, in the order they asked.
func (w *e2eWorld) leaseHolders(status state.SimLeaseStatus) []string {
	var holders []string
	for _, lease := range w.loop.canonical.Simulators.Leases {
		if lease.Status == status {
			holders = append(holders, lease.OrderID+"/"+lease.AgentID)
		}
	}
	return holders
}

// onePixelPNG is a 1×1 PNG, a screenshot as small as one can be.
var onePixelPNG = string([]byte{
	0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
	0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01, 0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4,
	0x89, 0x00, 0x00, 0x00, 0x0d, 0x49, 0x44, 0x41, 0x54, 0x78, 0x9c, 0x63, 0xf8, 0xff, 0xff, 0x3f,
	0x00, 0x05, 0xfe, 0x02, 0xfe, 0xa7, 0x35, 0x81, 0x84, 0x00, 0x00, 0x00, 0x00, 0x49, 0x45, 0x4e,
	0x44, 0xae, 0x42, 0x60, 0x82,
})

// e2eGitStatus is git status --porcelain in dir.
func e2eGitStatus(t *testing.T, dir string) string {
	t.Helper()
	return e2eGit(t, dir, "status", "--porcelain")
}

func readIn(t *testing.T, dir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// scratchFile writes a file outside every worktree and returns its path.
func (w *e2eWorld) scratchFile(name, content string) string {
	w.t.Helper()
	path := filepath.Join(w.scratch, name)
	writeIn(w.t, w.scratch, name, content)
	return path
}

// assertProofCurrent checks that order's published proof holds want
// current items, none of them stale at its PR's head by proof.Stale, as
// the review page judges them.
func (w *e2eWorld) assertProofCurrent(orderID string, want int) {
	w.t.Helper()
	head := w.loop.canonical.Orders[orderID].Delivery.HeadSHA
	dir, err := w.layout.ProofState(orderID)
	if err != nil {
		w.t.Fatal(err)
	}
	manifest, err := proof.Read(dir)
	if err != nil {
		w.t.Fatal(err)
	}
	superseded := proof.Superseded(manifest.Items, nil)
	current := 0
	for i, item := range manifest.Items {
		if superseded[i] {
			continue
		}
		current++
		if stale, err := proof.Stale(w.layout.State, item.Kind, item.SHA, head); stale || err != nil {
			w.t.Errorf("order %s: %s proof %q at %s is stale at the head %s (%v)", orderID, item.Kind, item.Title, item.SHA, head, err)
		}
	}
	if current != want {
		w.t.Errorf("order %s: current proof items = %d, want %d", orderID, current, want)
	}
}
