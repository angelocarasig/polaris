package loop

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/angelocarasig/polaris/dispatcher"
	loopruntime "github.com/angelocarasig/polaris/runtime"
)

// The end-to-end harness runs the real loop on a real git project, with a
// fake runtime whose sessions stand in for the agents: the test acts as
// each agent by running the real polaris binary with the session's
// environment, as an agent's shell would, while it cycles the loop. Only
// the model, GitHub and simctl are fakes.

// buildPolaris builds the polaris binary for one test.
func buildPolaris(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("the end-to-end loop test builds polaris; skipped with -short")
	}
	bin := filepath.Join(t.TempDir(), "polaris")
	cmd := exec.Command("go", "build", "-o", bin, "github.com/angelocarasig/polaris")
	cmd.Dir = ".."
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build polaris: %v\n%s", err, out)
	}
	return bin
}

// e2eController records what is sent into a session, as Claude Code's
// stream-json input would receive it.
type e2eController struct {
	mu       sync.Mutex
	messages []string
}

func (c *e2eController) SendMessage(_ context.Context, prompt string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.messages = append(c.messages, prompt)
	return nil
}

func (c *e2eController) Interrupt(context.Context) error { return nil }
func (c *e2eController) Steerable() bool                 { return true }
func (c *e2eController) Idle() bool                      { return true }

func (c *e2eController) received() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.messages...)
}

// e2eSession is one dispatched session: the agent the test plays.
type e2eSession struct {
	req        loopruntime.DispatchRequest
	id         string
	done       chan struct{}
	controller *e2eController

	mu     sync.Mutex
	status string
	cost   float64
}

func (s *e2eSession) ID() string { return s.id }
func (s *e2eSession) Outcome() loopruntime.SessionOutcome {
	s.mu.Lock()
	defer s.mu.Unlock()
	return loopruntime.SessionOutcome{Status: dispatcher.SessionStatus(s.status)}
}
func (s *e2eSession) Done() <-chan struct{} { return s.done }
func (s *e2eSession) TotalCost() float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cost
}
func (s *e2eSession) VerdictPath() string                     { return "" }
func (s *e2eSession) Controller() loopruntime.AgentController { return s.controller }
func (s *e2eSession) Terminate() error                        { s.end("cancelled"); return nil }
func (s *e2eSession) ForceKill() error                        { s.end("killed"); return nil }

// end finishes the session with status, as the process exiting would.
func (s *e2eSession) end(status string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case <-s.done:
		return
	default:
	}
	s.status = status
	close(s.done)
}

func (s *e2eSession) ended() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

// env is the session's environment value for name.
func (s *e2eSession) env(name string) string { return s.req.EnvVars[name] }

// e2eRuntime dispatches e2eSessions and keeps them, in order.
type e2eRuntime struct {
	mu       sync.Mutex
	sessions []*e2eSession
}

func (r *e2eRuntime) Dispatch(_ context.Context, req loopruntime.DispatchRequest) (loopruntime.SessionHandle, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := &e2eSession{
		req:        req,
		id:         req.Name + "-id",
		done:       make(chan struct{}),
		controller: &e2eController{},
		status:     "running",
	}
	r.sessions = append(r.sessions, s)
	return s, nil
}

func (r *e2eRuntime) Terminate(h loopruntime.SessionHandle) error { return h.Terminate() }
func (r *e2eRuntime) ForceKill(h loopruntime.SessionHandle) error { return h.ForceKill() }
func (r *e2eRuntime) Recover(context.Context) ([]loopruntime.RecoveredSession, error) {
	return nil, nil
}

func (r *e2eRuntime) all() []*e2eSession {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]*e2eSession(nil), r.sessions...)
}

// e2eGit runs git in dir as an agent, failing the test on error.
func e2eGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.email=agent@polaris.test", "-c", "user.name=agent", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		t.Fatalf("git %s in %s: %v\n%s%s", strings.Join(args, " "), dir, err, out.String(), errOut.String())
	}
	return strings.TrimSpace(out.String())
}

func writeIn(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
