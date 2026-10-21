package snapshot

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/angelocarasig/polaris/internal/projection"
	"github.com/angelocarasig/polaris/loop"
	"github.com/angelocarasig/polaris/mise"
)

// costCacheMax caps the session cost cache. Past it the cache is cleared.
const costCacheMax = 4096

// metaCosts reads the cost a session's meta.json records. Snapshots are
// rebuilt on every broadcast, so a meta is read again only when its size or
// modification time changed. Safe for concurrent use.
type metaCosts struct {
	mu    sync.Mutex
	cache map[string]metaCost
}

type metaCost struct {
	mod  time.Time
	size int64
	cost float64
	ok   bool
}

// sessionMetaCosts is shared by every snapshot build.
var sessionMetaCosts = &metaCosts{cache: map[string]metaCost{}}

// cost is the total_cost_usd session's meta.json under runtimeDir records,
// and whether it records one. A session ID that is not a plain name is
// never read.
func (c *metaCosts) cost(runtimeDir, sessionID string) (float64, bool) {
	if sessionID == "" || filepath.Base(sessionID) != sessionID || sessionID == "." || sessionID == ".." {
		return 0, false
	}
	path := filepath.Join(runtimeDir, "sessions", sessionID, "meta.json")
	info, err := os.Stat(path)
	if err != nil {
		return 0, false
	}
	c.mu.Lock()
	cached, ok := c.cache[path]
	c.mu.Unlock()
	if ok && cached.mod.Equal(info.ModTime()) && cached.size == info.Size() {
		return cached.cost, cached.ok
	}
	entry := metaCost{mod: info.ModTime(), size: info.Size()}
	if data, err := os.ReadFile(path); err == nil {
		var meta struct {
			TotalCostUSD *float64 `json:"total_cost_usd"`
		}
		if json.Unmarshal(data, &meta) == nil && meta.TotalCostUSD != nil {
			entry.cost, entry.ok = *meta.TotalCostUSD, true
		}
	}
	c.mu.Lock()
	if len(c.cache) >= costCacheMax {
		clear(c.cache)
	}
	c.cache[path] = entry
	c.mu.Unlock()
	return entry.cost, entry.ok
}

// sessionCosts is the cost of every session the snapshot knows: live cooks
// at their live cost, or their meta's when it is higher; finished cooks in
// the recent history; and every order's stage attempts, driver and agent
// attempts, at the cost their meta.json records. A session with neither a
// live cost nor a recorded one is left out. Never nil.
func sessionCosts(runtimeDir string, cooks []loop.CookSummary, history []mise.HistoryItem, orders []projection.OrderProjection) map[string]float64 {
	costs := map[string]float64{}
	recorded := func(id string) {
		if _, seen := costs[id]; seen {
			return
		}
		if cost, ok := sessionMetaCosts.cost(runtimeDir, id); ok {
			costs[id] = cost
		}
	}
	for _, cook := range cooks {
		cost := cook.TotalCostUSD
		if meta, ok := sessionMetaCosts.cost(runtimeDir, cook.SessionID); ok && meta > cost {
			cost = meta
		}
		costs[cook.SessionID] = cost
	}
	for _, item := range history {
		recorded(item.SessionID)
	}
	for _, order := range orders {
		for _, stage := range order.Stages {
			recorded(stage.SessionID)
			for _, attempt := range stage.EarlierAttempts {
				recorded(attempt.SessionID)
			}
		}
		if order.Driver != nil {
			recorded(order.Driver.SessionID)
		}
		for _, agent := range order.Agents {
			recorded(agent.SessionID)
			for _, attempt := range agent.Attempts {
				recorded(attempt.SessionID)
			}
		}
	}
	delete(costs, "")
	return costs
}

// totalCost sums costs in session order, so the same costs always give
// the same total.
func totalCost(costs map[string]float64) float64 {
	total := 0.0
	for _, id := range slices.Sorted(maps.Keys(costs)) {
		total += costs[id]
	}
	return total
}
