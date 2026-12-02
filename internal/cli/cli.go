package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/failure"
)

// Build carries what the root package embeds: the VERSION file and the
// built web UI. go:embed cannot reach either from here.
type Build struct {
	// Version is the raw VERSION file contents.
	Version string
	// UI is the web client rooted at ui/dist/client, or nil when the UI was
	// not built.
	UI fs.FS
}

// Main runs the polaris command tree and returns the process exit code.
func Main(build Build) int {
	if err := NewRootCmd(build).ExecuteContext(context.Background()); err != nil {
		return reportExit(os.Stderr, err)
	}
	return 0
}

// reportExit prints err, unless it has no message, and returns the exit
// code an exitCodeError in it carries, else 1.
func reportExit(w io.Writer, err error) int {
	if msg := err.Error(); msg != "" {
		fmt.Fprintln(w, msg)
	}
	var coded exitCodeError
	if errors.As(err, &coded) {
		return coded.ExitCode()
	}
	return 1
}

// reportConfigDiagnostics prints each diagnostic and aborts `start` when any
// is fatal. Other commands only warn.
func reportConfigDiagnostics(w io.Writer, commandName string, validation config.ValidationResult) error {
	for _, diagnostic := range validation.Diagnostics {
		line := fmt.Sprintf(
			"config %s: %s: %s",
			strings.ToLower(string(diagnostic.Severity)),
			diagnostic.FieldPath,
			diagnostic.Message,
		)
		if diagnostic.Fix != "" {
			line += " Fix: " + diagnostic.Fix
		}
		fmt.Fprintln(w, line)
	}

	if commandName == "start" && len(validation.Fatals()) > 0 {
		return newStartAbortEnvelope(
			"fatal config diagnostics prevent start",
			failure.FailureClassBackendInvariant,
			nil,
		)
	}
	return nil
}
