package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/failure"
)

func main() {
	if err := NewRootCmd().ExecuteContext(context.Background()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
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
