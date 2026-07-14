package loop

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/angelocarasig/polaris/internal/filex"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
)

// commitSHA matches a full hex commit SHA (SHA-1 or SHA-256).
var commitSHA = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// Land script files under state/land/<order>: checks.sh writes the local
// test run and the head it ran on; merge.sh copies the run to
// <baseline_dir>/<merge sha>.json once GitHub reports the merge commit.
const (
	landTestsFile    = "tests.json"
	landTestsSHAFile = "tests.sha"
)

// writeLandBaseline records the land stage's local test run as the coverage
// baseline of mergeSHA, the job merge.sh does after the merge. The loop stops
// the land session as soon as it sees pr_merged, which can be before merge.sh
// got the merge commit, so the loop writes the baseline itself. It writes
// only a run made on one of heads (the proved head or the merged head), never
// replaces a baseline that exists, and reports false when there was nothing
// to write.
func writeLandBaseline(layout paths.Layout, orderID, mergeSHA string, heads ...string) (bool, error) {
	mergeSHA = strings.TrimSpace(mergeSHA)
	if !commitSHA.MatchString(mergeSHA) {
		return false, nil
	}
	dir, err := layout.LandState(orderID)
	if err != nil {
		return false, err
	}
	stamp, err := os.ReadFile(filepath.Join(dir, landTestsSHAFile))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read land tests head: %w", err)
	}
	tested := strings.TrimSpace(string(stamp))
	if !commitSHA.MatchString(tested) || !testedHead(tested, heads) {
		return false, nil
	}
	target := filepath.Join(layout.ProofBaseline, mergeSHA+".json")
	if filepath.Dir(target) != filepath.Clean(layout.ProofBaseline) {
		return false, fmt.Errorf("baseline path %s is outside %s", target, layout.ProofBaseline)
	}
	if _, err := os.Lstat(target); err == nil {
		return false, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("stat baseline %s: %w", target, err)
	}
	data, err := os.ReadFile(filepath.Join(dir, landTestsFile))
	if errors.Is(err, os.ErrNotExist) || (err == nil && len(data) == 0) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read land tests: %w", err)
	}
	if err := filex.WriteFileAtomic(target, data); err != nil {
		return false, fmt.Errorf("write baseline %s: %w", target, err)
	}
	return true, nil
}

// recordLandBaseline writes the merged order's coverage baseline, as
// writeLandBaseline describes, after the loop stopped its land session. A
// failure only loses the next order's coverage delta, so it is logged.
func (l *Loop) recordLandBaseline(order state.OrderNode, merged reducer.PRMergedPayload) {
	heads := []string{merged.HeadSHA}
	if order.Delivery != nil {
		heads = append(heads, order.Delivery.HeadSHA)
	}
	wrote, err := writeLandBaseline(paths.New(l.projectDir), order.OrderID, merged.MergeSHA, heads...)
	switch {
	case err != nil:
		l.logger.Warn("write coverage baseline failed", "order_id", order.OrderID, "merge_sha", merged.MergeSHA, "error", err)
	case wrote:
		l.logger.Info("coverage baseline written", "order_id", order.OrderID, "merge_sha", merged.MergeSHA)
	}
}

func testedHead(tested string, heads []string) bool {
	for _, head := range heads {
		if strings.TrimSpace(head) == tested {
			return true
		}
	}
	return false
}
