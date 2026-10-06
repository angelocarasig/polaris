package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/angelocarasig/polaris/cmdmeta"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/loop"
	"github.com/spf13/cobra"
)

// issuePollInterval is how often issue create --wait reads canonical state.
// A var so tests can shorten it.
var issuePollInterval = 500 * time.Millisecond

func newIssueCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "issue",
		Short: cmdmeta.Short("issue"),
	}
	cmd.AddCommand(newIssueCreateCmd(app))
	return cmd
}

func newIssueCreateCmd(app *App) *cobra.Command {
	var title, description, descriptionFile, requestID string
	var labels []string
	var backlog, wait bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "create",
		Short: cmdmeta.Short("issue", "create"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(title) == "" {
				return errors.New("--title is required")
			}
			if descriptionFile != "" {
				if description != "" {
					return errors.New("--description and --description-file both set; give one")
				}
				text, err := readDescription(app, descriptionFile, cmd.InOrStdin())
				if err != nil {
					return err
				}
				description = strings.TrimSpace(text)
			}
			if requestID == "" {
				id, err := issueRequestID(title, description, labels, backlog)
				if err != nil {
					return err
				}
				requestID = id
			}
			runtimeDir, err := app.RuntimeDir()
			if err != nil {
				return err
			}
			control := loop.ControlCommand{
				ID: requestID, Action: "issue-create", Title: title, Description: description, Labels: labels, Backlog: backlog,
			}
			ack, err := loop.SendControl(cmd.Context(), runtimeDir, control, controlWait)
			if err != nil {
				return err
			}
			if ack.Status == "error" {
				return errors.New(ack.Message)
			}
			if !wait {
				return printJSON(cmd.OutOrStdout(), map[string]string{"request_id": requestID, "status": "requested"})
			}
			return waitForIssue(cmd, runtimeDir, requestID, timeout)
		},
	}
	cmd.Flags().StringVar(&title, "title", "", "Issue title (required)")
	cmd.Flags().StringVar(&description, "description", "", "Issue description, markdown")
	cmd.Flags().StringVar(&descriptionFile, "description-file", "", "Read the description from this file, or - for stdin")
	cmd.Flags().StringArrayVar(&labels, "label", nil, "Label to add; repeat for more")
	cmd.Flags().BoolVar(&backlog, "backlog", false, "File it in the tracker's backlog, which Polaris does not schedule")
	cmd.Flags().StringVar(&requestID, "request-id", "", "Request ID that makes a repeat file nothing new (default: from the order, title, description, labels and --backlog)")
	cmd.Flags().BoolVar(&wait, "wait", false, "Wait until the tracker files it, then print its key and URL")
	cmd.Flags().DurationVar(&timeout, "timeout", 2*time.Minute, "How long --wait waits")
	return cmd
}

func readDescription(app *App, path string, stdin io.Reader) (string, error) {
	if path == "-" {
		data, err := io.ReadAll(stdin)
		if err != nil {
			return "", fmt.Errorf("read the description from stdin: %w", err)
		}
		return string(data), nil
	}
	dir, err := app.callerDir()
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(resolveAgainst(dir, path))
	if err != nil {
		return "", fmt.Errorf("read the description: %w", err)
	}
	return string(data), nil
}

// issueRequestID derives the request ID inside an order from the order and
// everything the issue is filed with (title, description, labels in any
// order, and whether it goes to the backlog), so asking again files
// nothing new but asking for something else does; outside an order it is
// random.
func issueRequestID(title, description string, labels []string, backlog bool) (string, error) {
	order := strings.TrimSpace(os.Getenv("POLARIS_ORDER_ID"))
	if order == "" {
		suffix := make([]byte, 6)
		if _, err := rand.Read(suffix); err != nil {
			return "", err
		}
		return "issue-" + hex.EncodeToString(suffix), nil
	}
	sorted := slices.Sorted(slices.Values(labels))
	sum := sha256.Sum256([]byte(strings.Join([]string{
		strings.TrimSpace(title),
		strings.TrimSpace(description),
		strings.Join(sorted, "\x1f"),
		strconv.FormatBool(backlog),
	}, "\x00")))
	return "issue-" + order + "-" + hex.EncodeToString(sum[:6]), nil
}

// waitForIssue polls canonical state until the tracker_create effect for
// requestID ends, then prints the filed issue or returns the tracker's
// refusal.
func waitForIssue(cmd *cobra.Command, runtimeDir, requestID string, timeout time.Duration) error {
	effectID := reducer.TrackerCreateEffectID(requestID)
	deadline := time.Now().Add(timeout)
	for {
		// Until the loop writes its first snapshot there is nothing to read
		// yet: keep waiting.
		snapshot, err := reducer.ReadSnapshot(filepath.Join(runtimeDir, "state.snapshot.json"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		for _, record := range snapshot.EffectLedger {
			if record.EffectID != effectID {
				continue
			}
			switch record.Status {
			case reducer.EffectLedgerDone:
				var result loop.TrackerCreateResult
				if record.Result != nil {
					_ = json.Unmarshal(record.Result.Payload, &result)
				}
				if result.Key == "" {
					// The refusal is kept under this request ID, so the same
					// command would only read it again.
					return fmt.Errorf("the tracker refused issue %s: %s; fix the request and pass a new --request-id to retry", requestID, result.Error)
				}
				return printJSON(cmd.OutOrStdout(), map[string]string{"request_id": requestID, "key": result.Key, "url": result.URL, "title": result.Title})
			case reducer.EffectLedgerFailed:
				message := "no reason given"
				if record.Result != nil && record.Result.Error != "" {
					message = record.Result.Error
				}
				return fmt.Errorf("filing issue %s failed: %s", requestID, message)
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the tracker has not filed issue %s within %s; it stays queued, and running the same command again waits for it", requestID, timeout)
		}
		select {
		case <-cmd.Context().Done():
			return cmd.Context().Err()
		case <-time.After(issuePollInterval):
		}
	}
}
