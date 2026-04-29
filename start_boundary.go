package main

import (
	"strings"

	"github.com/angelocarasig/polaris/internal/failure"
)

// StartBoundaryOutcome classifies startup boundary handling.
type StartBoundaryOutcome string

const (
	StartBoundaryOutcomeAbort       StartBoundaryOutcome = "abort"
	StartBoundaryOutcomeWarningOnly StartBoundaryOutcome = "warning-only"
)

// StartFailureEnvelope describes classified startup boundary outcomes.
type StartFailureEnvelope struct {
	Outcome        StartBoundaryOutcome
	Class          failure.FailureClass
	Recoverability failure.FailureRecoverability
	Message        string
	Cause          error
}

func (e StartFailureEnvelope) Error() string {
	message := strings.TrimSpace(e.Message)
	if message == "" {
		message = "startup boundary failed"
	}
	if e.Cause == nil {
		return message
	}
	return message + ": " + e.Cause.Error()
}

func (e StartFailureEnvelope) Unwrap() error {
	return e.Cause
}

func newStartAbortEnvelope(
	message string,
	class failure.FailureClass,
	cause error,
) StartFailureEnvelope {
	return StartFailureEnvelope{
		Outcome:        StartBoundaryOutcomeAbort,
		Class:          class,
		Recoverability: failure.RecoverabilityForClass(class),
		Message:        message,
		Cause:          cause,
	}
}

func newStartWarningOnlyEnvelope(message string, cause error) StartFailureEnvelope {
	class := failure.FailureClassWarningOnly
	return StartFailureEnvelope{
		Outcome:        StartBoundaryOutcomeWarningOnly,
		Class:          class,
		Recoverability: failure.RecoverabilityForClass(class),
		Message:        message,
		Cause:          cause,
	}
}
