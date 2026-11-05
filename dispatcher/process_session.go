package dispatcher

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/angelocarasig/polaris/event"
	"github.com/angelocarasig/polaris/internal/filex"
	"github.com/angelocarasig/polaris/parse"
)

const (
	// canonicalOffsetFile records how much of canonical.ndjson Polaris has
	// consumed, so a reattach neither repeats nor skips events.
	canonicalOffsetFile = "canonical.offset"
	// followInterval is how often a session reads its host's new output.
	followInterval = 50 * time.Millisecond
	// offsetSaveInterval is the least time between offset saves while a
	// session runs; stopping or detaching saves it at once.
	offsetSaveInterval = time.Second
	// hostLostExitCode is the exit code of a session whose host is gone
	// without recording the agent's exit: it crashed or was killed.
	hostLostExitCode = 1
)

// sessionHost is the process a processSession follows: its session host.
type sessionHost interface {
	alive() bool
	Terminate() error
	ForceKill() error
}

// processSession implements Session for an agent run by a session host. It
// follows the canonical events the host writes to canonical.ndjson, and
// steers the agent through the input file the host forwards. Detaching
// stops following and leaves the agent running for a later reattach.
type processSession struct {
	sessionBase
	host       sessionHost
	controller *claudeController // nil for non-steerable sessions
	warnings   []string
	dir        string

	// offset is how much of canonical.ndjson has been consumed; savedOffset
	// and savedAt are its last save. Only the follow goroutine touches them
	// while it runs.
	offset      int64
	savedOffset int64
	savedAt     time.Time

	detach     chan struct{}
	detachOnce sync.Once
	followed   chan struct{}
}

type processSessionConfig struct {
	id            string
	host          sessionHost
	eventWriter   *event.EventWriter
	canonicalPath string
	stampedPath   string
	prompt        string
	warnings      []string
	controller    *claudeController // nil for non-steerable sessions
	sink          SessionEventSink
}

func newProcessSession(cfg processSessionConfig) *processSession {
	return &processSession{
		sessionBase: newSessionBase(sessionBaseConfig{
			id:            cfg.id,
			eventWriter:   cfg.eventWriter,
			stampedPath:   cfg.stampedPath,
			canonicalPath: cfg.canonicalPath,
			prompt:        cfg.prompt,
			sink:          cfg.sink,
		}),
		host:       cfg.host,
		controller: cfg.controller,
		warnings:   append([]string(nil), cfg.warnings...),
		dir:        filepath.Dir(cfg.canonicalPath),
		detach:     make(chan struct{}),
		followed:   make(chan struct{}),
	}
}

func (s *processSession) start(ctx context.Context) {
	s.writeInitialHeartbeat()
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer close(s.followed)
		s.follow(ctx)
	}()
	go s.closeEventsWhenDone()

	for _, warning := range s.warnings {
		s.publish(SessionEvent{
			Type:      "warning",
			Message:   warning,
			Timestamp: nowUTC(),
		})
	}
}

// follow consumes the host's canonical events as they are written. Once
// the host has recorded the agent's exit, or is gone without recording it,
// it consumes the rest and resolves the session. A cancelled ctx or Detach
// stops it without resolving anything: the agent runs on.
func (s *processSession) follow(ctx context.Context) {
	ticker := time.NewTicker(followInterval)
	defer ticker.Stop()
	for {
		// Look for the exit before reading: everything the host wrote
		// before recording it is then read too.
		exitCode, exited := readHostExit(s.dir)
		lost := !exited && !s.host.alive()
		if lost {
			// The host records the exit just before it exits.
			exitCode, exited = readHostExit(s.dir)
			lost = !exited
		}
		s.consumeNewLines()
		if exited || lost {
			if lost {
				exitCode = hostLostExitCode
			}
			s.saveOffset()
			s.closeStreamDone()
			s.resolveAndMarkDone(exitCode, false)
			return
		}
		if time.Since(s.savedAt) >= offsetSaveInterval {
			s.saveOffset()
		}
		select {
		case <-ctx.Done():
			s.saveOffset()
			return
		case <-s.detach:
			s.saveOffset()
			return
		case <-s.done:
			s.saveOffset()
			s.closeStreamDone()
			return
		case <-ticker.C:
		}
	}
}

// consumeNewLines consumes the whole lines written to canonical.ndjson
// since the offset.
func (s *processSession) consumeNewLines() {
	data, err := readFrom(s.canonicalPath, s.offset)
	if err != nil {
		return
	}
	end := bytes.LastIndexByte(data, '\n')
	if end < 0 {
		return
	}
	for _, line := range bytes.Split(data[:end], []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		s.consumeCanonicalLine(line, s.processHook)
	}
	s.offset += int64(end + 1)
}

func (s *processSession) saveOffset() {
	s.savedAt = time.Now()
	if s.offset == s.savedOffset {
		return
	}
	if err := filex.WriteFileAtomic(filepath.Join(s.dir, canonicalOffsetFile), []byte(strconv.FormatInt(s.offset, 10))); err != nil {
		return
	}
	s.savedOffset = s.offset
}

// restore picks up where an earlier Polaris stopped following the session:
// at its saved offset, with what the events before it established (cost,
// completion, whether the prompt was logged) and the agent's turn state.
func (s *processSession) restore() {
	data, err := os.ReadFile(filepath.Join(s.dir, canonicalOffsetFile))
	if err != nil {
		return
	}
	offset, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
	if err != nil || offset <= 0 {
		return
	}
	consumed, err := os.ReadFile(s.canonicalPath)
	if err != nil {
		return
	}
	if offset > int64(len(consumed)) {
		offset = int64(len(consumed))
	}
	s.offset, s.savedOffset = offset, offset
	results := 0
	for _, line := range bytes.Split(consumed[:offset], []byte("\n")) {
		var ce parse.CanonicalEvent
		if err := json.Unmarshal(bytes.TrimSpace(line), &ce); err != nil || ce.Type == parse.EventDelta {
			continue
		}
		s.observeCanonicalEvent(ce)
		if ce.Type == parse.EventResult {
			results++
		}
		if ce.CostUSD > 0 {
			s.costUSD += ce.CostUSD
		}
	}
	s.trackerMu.Lock()
	s.promptLogged = s.sawInit
	s.trackerMu.Unlock()
	if s.controller != nil {
		// Each message sent starts a turn that ends with a result.
		s.controller.restoreTurn(countUserMessages(filepath.Join(s.dir, hostStdinFile)) > results)
	}
}

// countUserMessages counts the stream-json user messages in a session's
// input.
func countUserMessages(path string) int {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, scannerInitialBuffer), scannerMaxBuffer)
	count := 0
	for scanner.Scan() {
		var msg struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(scanner.Bytes(), &msg) == nil && msg.Type == "user" {
			count++
		}
	}
	return count
}

func (s *processSession) processHook(ce parse.CanonicalEvent) {
	s.observeCanonicalEvent(ce)
	if s.controller != nil {
		s.controller.NotifyEvent(string(ce.Type))
	}
}

func (s *processSession) Terminate() error {
	return s.host.Terminate()
}

func (s *processSession) ForceKill() error {
	err := s.host.ForceKill()
	if err != nil {
		return err
	}
	s.markDone("killed")
	return nil
}

// Detach stops following the session and saves how far it got, leaving the
// agent running: a later Polaris reattaches to it. The session is never
// done after it.
func (s *processSession) Detach() bool {
	s.detachOnce.Do(func() { close(s.detach) })
	<-s.followed
	return true
}

func (s *processSession) Controller() AgentController {
	if s.controller != nil {
		return s.controller
	}
	return noopController{}
}

var _ Session = (*processSession)(nil)
