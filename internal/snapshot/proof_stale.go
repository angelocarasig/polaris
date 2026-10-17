package snapshot

import (
	"sync"

	"github.com/angelocarasig/polaris/proof"
)

// staleCacheMax caps the staleness cache. Past it the cache is cleared.
const staleCacheMax = 4096

// staleChecker decides whether proof registered at one commit is out of date
// at another, by proof.Stale. The answer for a kind and a commit pair never
// changes, so it is cached: snapshots are rebuilt on every broadcast and
// would otherwise run git once per proof item each time. Safe for
// concurrent use.
type staleChecker struct {
	mu    sync.Mutex
	cache map[staleKey]bool
}

type staleKey struct {
	dir      string
	kind     proof.Kind
	from, to string
}

// proofStale is shared by every snapshot build.
var proofStale = &staleChecker{cache: map[staleKey]bool{}}

// isStale reports whether proof of kind registered at from is out of date
// at to, the order's head, in the repository containing dir. Only git's
// answers for two commits are cached: a git failure (a timeout may pass) is
// retried by the next snapshot, and a value that is no commit is never a
// key.
func (c *staleChecker) isStale(dir string, kind proof.Kind, from, to string) bool {
	key := staleKey{dir, kind, from, to}
	c.mu.Lock()
	stale, ok := c.cache[key]
	c.mu.Unlock()
	if ok {
		return stale
	}
	stale, err := proof.Stale(dir, kind, from, to)
	if err != nil || !proof.IsCommitSHA(from) || !proof.IsCommitSHA(to) {
		return stale
	}
	c.mu.Lock()
	if len(c.cache) >= staleCacheMax {
		clear(c.cache)
	}
	c.cache[key] = stale
	c.mu.Unlock()
	return stale
}
