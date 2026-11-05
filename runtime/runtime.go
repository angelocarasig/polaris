package runtime

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/angelocarasig/polaris/dispatcher"
)

// DispatchRequest is shared with the existing dispatcher boundary.
type DispatchRequest = dispatcher.DispatchRequest

// AgentController aliases dispatcher.AgentController so loop/ doesn't import dispatcher.
type AgentController = dispatcher.AgentController

// NoopController returns a controller that rejects all steering attempts.
var NoopController = dispatcher.NoopController

// SyncResult aliases dispatcher.SyncResult so loop/ doesn't import dispatcher.
type SyncResult = dispatcher.SyncResult

// SessionOutcome aliases dispatcher.SessionOutcome so loop/ doesn't import dispatcher.
type SessionOutcome = dispatcher.SessionOutcome

// SessionStatus aliases dispatcher.SessionStatus so loop/ doesn't import dispatcher.
type SessionStatus = dispatcher.SessionStatus

// Sync result type constants.
const (
	SyncResultTypeNone   = dispatcher.SyncResultTypeNone
	SyncResultTypeBranch = dispatcher.SyncResultTypeBranch
)

// Session status constants re-exported for loop/.
const (
	StatusCompleted = dispatcher.StatusCompleted
	StatusFailed    = dispatcher.StatusFailed
	StatusCancelled = dispatcher.StatusCancelled
	StatusKilled    = dispatcher.StatusKilled
)

// SessionHandle is a runtime-agnostic session contract.
type SessionHandle interface {
	ID() string
	Outcome() SessionOutcome
	Done() <-chan struct{}
	TotalCost() float64
	Terminate() error
	ForceKill() error
	VerdictPath() string
	Controller() AgentController
}

// RecoveredSession is discovered from a runtime during startup recovery.
type RecoveredSession struct {
	OrderID       string
	SessionHandle SessionHandle
	RuntimeName   string
	Reason        string
}

// Runtime dispatches, observes, and recovers sessions for one platform.
type Runtime interface {
	Dispatch(ctx context.Context, req DispatchRequest) (SessionHandle, error)
	Terminate(handle SessionHandle) error
	ForceKill(handle SessionHandle) error
	Recover(ctx context.Context) ([]RecoveredSession, error)
}

// Reattacher is a Runtime that can follow again a session an earlier loop
// started, when the session outlived that loop.
type Reattacher interface {
	Reattach(ctx context.Context, sessionID string) (SessionHandle, error)
}

// Detach stops following a session and leaves it running, for a later loop
// to reattach to. It reports false, doing nothing, for a session that
// cannot run on without the loop.
func Detach(handle SessionHandle) bool {
	d, ok := handle.(detacher)
	return ok && d.Detach()
}

// Detachable reports whether Detach leaves the session running.
func Detachable(handle SessionHandle) bool {
	d, ok := handle.(detacher)
	return ok && d.Detachable()
}

type detacher interface {
	Detach() bool
	Detachable() bool
}

type dispatcherSessionHandle struct {
	session    dispatcher.Session
	runtimeDir string
}

func (s dispatcherSessionHandle) ID() string              { return s.session.ID() }
func (s dispatcherSessionHandle) Outcome() SessionOutcome { return s.session.Outcome() }
func (s dispatcherSessionHandle) Done() <-chan struct{}   { return s.session.Done() }
func (s dispatcherSessionHandle) TotalCost() float64      { return s.session.TotalCost() }
func (s dispatcherSessionHandle) Terminate() error        { return s.session.Terminate() }
func (s dispatcherSessionHandle) ForceKill() error        { return s.session.ForceKill() }
func (s dispatcherSessionHandle) VerdictPath() string {
	return filepath.Join(s.runtimeDir, "quality", s.session.ID()+".json")
}
func (s dispatcherSessionHandle) Controller() AgentController {
	return s.session.Controller()
}
func (s dispatcherSessionHandle) Detach() bool {
	d, ok := s.session.(interface{ Detach() bool })
	return ok && d.Detach()
}
func (s dispatcherSessionHandle) Detachable() bool {
	_, ok := s.session.(interface{ Detach() bool })
	return ok
}

// IsProcessStartFailure reports whether err is a typed process launch failure.
func IsProcessStartFailure(err error) bool {
	var startErr dispatcher.ProcessStartError
	return errors.As(err, &startErr)
}
