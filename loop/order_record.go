package loop

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sync"

	agentwatch "github.com/angelocarasig/polaris/agent"
)

// orderRecordIDPattern keeps an order ID taken from a log record to one
// plain path segment.
var orderRecordIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// orderRecorder appends LoopRecords to orders' loop.ndjson, one line at a
// time, so `polaris order timeline` can tell what the loop saw happen to
// an order after its log on stderr is gone.
type orderRecorder struct {
	runtimeDir string
	mu         sync.Mutex
}

// record appends rec to the order's loop.ndjson. It only writes into an
// order directory that exists: an order with no handover documents yet,
// or a test's loop, gets none. A failure is dropped: the record is a
// courtesy, and logging it would recurse.
func (r *orderRecorder) record(orderID string, rec agentwatch.LoopRecord) {
	if r == nil || r.runtimeDir == "" || !orderRecordIDPattern.MatchString(orderID) {
		return
	}
	if info, err := os.Stat(agentwatch.OrderDir(r.runtimeDir, orderID)); err != nil || !info.IsDir() {
		return
	}
	line, err := json.Marshal(rec)
	if err != nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	path := agentwatch.LoopRecordPath(r.runtimeDir, orderID)
	f, err := os.OpenFile(filepath.Clean(path), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	_, _ = f.Write(append(line, '\n'))
	_ = f.Close()
}

// orderRecordHandler passes every log record on, and records the warnings
// and errors that name an order (an "order" attribute) in its loop.ndjson.
type orderRecordHandler struct {
	inner    slog.Handler
	recorder *orderRecorder
	attrs    []slog.Attr
}

func newOrderRecordHandler(inner slog.Handler, recorder *orderRecorder) *orderRecordHandler {
	return &orderRecordHandler{inner: inner, recorder: recorder}
}

func (h *orderRecordHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.inner.Enabled(ctx, level)
}

func (h *orderRecordHandler) Handle(ctx context.Context, r slog.Record) error {
	err := h.inner.Handle(ctx, r)
	if r.Level < slog.LevelWarn {
		return err
	}
	attrs := map[string]string{}
	for _, a := range h.attrs {
		attrs[a.Key] = a.Value.String()
	}
	r.Attrs(func(a slog.Attr) bool {
		attrs[a.Key] = a.Value.String()
		return true
	})
	orderID := attrs["order"]
	if orderID == "" {
		return err
	}
	delete(attrs, "order")
	h.recorder.record(orderID, agentwatch.LoopRecord{
		At: r.Time.UTC(), Kind: agentwatch.LoopRecordWarning, Level: r.Level.String(), Message: r.Message, Attrs: attrs,
	})
	return err
}

func (h *orderRecordHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &orderRecordHandler{inner: h.inner.WithAttrs(attrs), recorder: h.recorder, attrs: append(append([]slog.Attr{}, h.attrs...), attrs...)}
}

func (h *orderRecordHandler) WithGroup(name string) slog.Handler {
	return &orderRecordHandler{inner: h.inner.WithGroup(name), recorder: h.recorder, attrs: h.attrs}
}

// recordSimCloned notes in the order's loop.ndjson that a simulator lease
// of it was granted and cloned.
func (l *Loop) recordSimCloned(orderID, holder, leaseID, name, udid string) {
	l.orderRecords.record(orderID, agentwatch.LoopRecord{
		At: l.deps.Now().UTC(), Kind: agentwatch.LoopRecordSimCloned, Level: slog.LevelInfo.String(),
		Message: fmt.Sprintf("%s's simulator %s cloned", holder, leaseID),
		Attrs:   map[string]string{"holder": holder, "lease": leaseID, "name": name, "udid": udid},
	})
}

// recordReattached notes in the order's loop.ndjson that a session of it
// was followed again after a restart of Polaris; holder is the agent ID,
// or "stage <n>".
func (l *Loop) recordReattached(orderID, holder, sessionID string) {
	l.orderRecords.record(orderID, agentwatch.LoopRecord{
		At: l.deps.Now().UTC(), Kind: agentwatch.LoopRecordReattached, Level: slog.LevelInfo.String(),
		Message: fmt.Sprintf("%s's session reattached after a restart", holder),
		Attrs:   map[string]string{"holder": holder, "session": sessionID},
	})
}
