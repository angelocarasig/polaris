package agent

import (
	"path/filepath"

	"github.com/fsnotify/fsnotify"
)

// SnapshotFile is the canonical state snapshot Read reads the agents from.
const SnapshotFile = "state.snapshot.json"

// WatchSnapshot signals on the returned channel each time the loop writes
// the state snapshot in runtimeDir, so a watch wakes when an agent may have
// changed. It watches the directory: the loop replaces the file, which
// would end a watch on the file itself. stop releases the watcher.
func WatchSnapshot(runtimeDir string) (wake <-chan struct{}, stop func(), err error) {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, nil, err
	}
	if err := watcher.Add(runtimeDir); err != nil {
		_ = watcher.Close()
		return nil, nil, err
	}
	signals := make(chan struct{}, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case event, ok := <-watcher.Events:
				if !ok {
					return
				}
				if filepath.Base(event.Name) != SnapshotFile || !event.Has(fsnotify.Create|fsnotify.Write|fsnotify.Rename) {
					continue
				}
				// One pending signal is enough: the watch reads the latest.
				select {
				case signals <- struct{}{}:
				default:
				}
			case _, ok := <-watcher.Errors:
				if !ok {
					return
				}
			}
		}
	}()
	return signals, func() {
		_ = watcher.Close()
		<-done
	}, nil
}
