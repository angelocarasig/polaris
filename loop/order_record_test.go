package loop

import (
	"bufio"
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"testing"

	agentwatch "github.com/angelocarasig/polaris/agent"
)

// TestWarningsNamingAnOrderAreRecorded keeps the loop's warnings that name
// an order in the order's loop.ndjson, passing every record on to the
// log, and records nothing for info, for warnings naming no order, or for
// an order with no directory.
func TestWarningsNamingAnOrderAreRecorded(t *testing.T) {
	runtimeDir := t.TempDir()
	if err := os.MkdirAll(agentwatch.OrderDir(runtimeDir, "ALE-1"), 0o755); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	logger := slog.New(newOrderRecordHandler(slog.NewTextHandler(&out, nil), &orderRecorder{runtimeDir: runtimeDir}))
	logger.With("order", "ALE-1").Warn("agent start failed", "agent", "teacher-2", "error", "boom")
	logger.Info("agent started", "order", "ALE-1")
	logger.Warn("no order here")
	logger.Warn("missing dir", "order", "ALE-2")
	logger.Warn("unsafe", "order", "../x")

	if c := bytes.Count(out.Bytes(), []byte("\n")); c != 5 {
		t.Fatalf("log got %d lines, want all 5:\n%s", c, out.String())
	}
	f, err := os.Open(agentwatch.LoopRecordPath(runtimeDir, "ALE-1"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var records []agentwatch.LoopRecord
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		var rec agentwatch.LoopRecord
		if err := json.Unmarshal(scanner.Bytes(), &rec); err != nil {
			t.Fatal(err)
		}
		records = append(records, rec)
	}
	if len(records) != 1 {
		t.Fatalf("records = %+v, want the one warning", records)
	}
	rec := records[0]
	if rec.Kind != agentwatch.LoopRecordWarning || rec.Message != "agent start failed" || rec.Attrs["agent"] != "teacher-2" || rec.Attrs["error"] != "boom" {
		t.Fatalf("record = %+v", rec)
	}
	if _, err := os.Stat(agentwatch.OrderDir(runtimeDir, "ALE-2")); !os.IsNotExist(err) {
		t.Fatal("a warning made an order directory")
	}
}
