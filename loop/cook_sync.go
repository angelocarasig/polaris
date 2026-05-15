package loop

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/angelocarasig/polaris/internal/stringx"
	loopruntime "github.com/angelocarasig/polaris/runtime"
)

// errSpritesDelivery is the stage failure of a session that pushed its work
// to a remote branch: delivery orders commit to a local order branch, which
// the sprites runtime does not support.
const errSpritesDelivery = "sprites runtime is not supported for delivery orders"

// sessionPushedBranch reports whether the cook's session pushed its work to a
// remote branch, as the sprites runtime does, instead of leaving it in the
// order worktree.
func (l *Loop) sessionPushedBranch(cook *cookHandle) (bool, error) {
	if cook.session == nil {
		return false, nil
	}
	sync, ok, err := l.readSessionSyncResult(cook.session.ID())
	if err != nil {
		return false, err
	}
	return ok && sync.Type == loopruntime.SyncResultTypeBranch, nil
}

// readSessionSyncResult reads the runtime sync result a session recorded in
// its spawn metadata, if any.
func (l *Loop) readSessionSyncResult(sessionID string) (loopruntime.SyncResult, bool, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return loopruntime.SyncResult{}, false, nil
	}
	path := filepath.Join(l.runtimeDir, "sessions", sessionID, "spawn.json")
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return loopruntime.SyncResult{}, false, nil
		}
		return loopruntime.SyncResult{}, false, fmt.Errorf("read spawn metadata: %w", err)
	}
	var payload struct {
		Sync loopruntime.SyncResult `json:"sync"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return loopruntime.SyncResult{}, false, fmt.Errorf("parse spawn metadata: %w", err)
	}
	if strings.TrimSpace(payload.Sync.Type) == "" && strings.TrimSpace(payload.Sync.Branch) == "" {
		return loopruntime.SyncResult{}, false, nil
	}
	payload.Sync.Type = stringx.Normalize(payload.Sync.Type)
	payload.Sync.Branch = strings.TrimSpace(payload.Sync.Branch)
	return payload.Sync, true, nil
}
