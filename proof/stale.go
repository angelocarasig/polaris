package proof

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// staleCheckTimeout bounds the git calls of one staleness check, so a
// wedged git cannot stall a caller.
const staleCheckTimeout = 5 * time.Second

// Stale reports whether proof of kind registered at commit from is out of
// date at commit to, in the repository containing dir: a path changed
// between them that Invalidates proof of that kind. With no to nothing is
// stale. A proof item without a commit counts as stale: it cannot be shown
// to be current. So does a value that is not a hex commit SHA: both come
// from files agents can write, and must never reach git as an option. When
// git cannot compare the two (an unknown commit, a timeout), the proof is
// stale and err says why; only answers with a nil err are final. The
// snapshot, a rebase's proof_stale and order ready all judge proof by it.
func Stale(dir string, kind Kind, from, to string) (bool, error) {
	switch {
	case to == "":
		return false, nil
	case from == "":
		return true, nil
	case !IsCommitSHA(from), !IsCommitSHA(to):
		return true, nil
	case from == to:
		return false, nil
	}
	changed, err := CodeChanged(dir, kind, from, to)
	if err != nil {
		return true, err
	}
	return changed, nil
}

// CodeChanged runs git diff between the two commits and reports whether any
// changed path Invalidates proof of kind, given the Facts the two commits
// hold.
func CodeChanged(dir string, kind Kind, from, to string) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), staleCheckTimeout)
	defer cancel()
	// --no-renames lists both sides of a rename, so moving code into a
	// markdown file still counts. -z keeps unusual paths unquoted.
	// --end-of-options stops git reading either revision as an option, as a
	// second guard behind IsCommitSHA.
	out, err := gitOutput(ctx, dir, "diff", "--name-only", "--no-renames", "-z", "--end-of-options", from, to)
	if err != nil {
		return false, err
	}
	changed := nulPaths(out)
	facts, err := readFacts(ctx, dir, kind, from, to, changed)
	if err != nil {
		return false, err
	}
	for _, p := range changed {
		if Invalidates(kind, p, facts) {
			return true, nil
		}
	}
	return false, nil
}

// Facts is what judging a changed path needs beyond the path, read from
// the two commits.
type Facts struct {
	// FeatureMap is the feature map's path at the head: [proof]
	// feature_map, else the one tracked *screens.json; "" when there is
	// none.
	FeatureMap string
	// ProofConfigChanged says config.toml's [proof] or [proof.ios]
	// section differs between the commits, or does not parse.
	ProofConfigChanged bool
	// Packages holds the folders with a package manifest at the head.
	Packages map[string]bool
}

const configPath = ".polaris/config.toml"

// packageManifests mark a package's folder, whose tests/ folder holds
// tests.
var packageManifests = []string{"package.json", "go.mod", "Package.swift", "Cargo.toml", "pyproject.toml"}

// readFacts reads what judging changed for kind needs, and only that: the
// proof sections of config.toml when it changed under a screenshot, video
// or perf; the feature map for the other kinds; the package folders when
// a nested tests/ folder changed.
func readFacts(ctx context.Context, dir string, kind Kind, from, to string, changed []string) (Facts, error) {
	var facts Facts
	var tree []string
	listTree := func() error {
		if tree != nil {
			return nil
		}
		// --full-tree lists the whole tree from the root: callers run in
		// .polaris/state, where ls-tree would list only that folder.
		out, err := gitOutput(ctx, dir, "ls-tree", "-r", "--full-tree", "--name-only", "-z", "--end-of-options", to)
		tree = nulPaths(out)
		return err
	}
	if isVisual(kind) {
		if slices.Contains(changed, configPath) {
			before, err := proofSections(ctx, dir, from)
			if err != nil {
				return facts, err
			}
			after, err := proofSections(ctx, dir, to)
			if err != nil {
				return facts, err
			}
			facts.ProofConfigChanged = before == nil || after == nil || !reflect.DeepEqual(before, after)
		}
		if slices.ContainsFunc(changed, inNestedTestsFolder) {
			if err := listTree(); err != nil {
				return facts, err
			}
			facts.Packages = map[string]bool{}
			for _, p := range tree {
				if slices.Contains(packageManifests, path.Base(p)) {
					facts.Packages[path.Dir(p)] = true
				}
			}
		}
		return facts, nil
	}

	config, err := readConfig(ctx, dir, to)
	if err != nil {
		return facts, err
	}
	if proofTable, ok := config["proof"].(map[string]any); ok {
		if configured, ok := proofTable["feature_map"].(string); ok && strings.TrimSpace(configured) != "" {
			facts.FeatureMap = path.Clean(strings.TrimSpace(configured))
			return facts, nil
		}
	}
	if !slices.ContainsFunc(changed, func(p string) bool { return strings.HasSuffix(p, "screens.json") }) {
		return facts, nil
	}
	if err := listTree(); err != nil {
		return facts, err
	}
	var maps []string
	for _, p := range tree {
		if strings.HasSuffix(p, "screens.json") {
			maps = append(maps, p)
		}
	}
	if len(maps) == 1 {
		facts.FeatureMap = maps[0]
	}
	return facts, nil
}

// proofSections is config.toml's proof table, [proof] with [proof.ios]
// inside it, at rev: empty when the file or the table is missing, nil
// when the file does not parse.
func proofSections(ctx context.Context, dir, rev string) (map[string]any, error) {
	config, err := readConfig(ctx, dir, rev)
	if err != nil || config == nil {
		return nil, err
	}
	table, _ := config["proof"].(map[string]any)
	if table == nil {
		table = map[string]any{}
	}
	return table, nil
}

// readConfig parses config.toml at rev: empty when rev has none, nil when
// it does not parse. Only git failing is an error.
func readConfig(ctx context.Context, dir, rev string) (map[string]any, error) {
	exists := exec.CommandContext(ctx, "git", "-C", dir, "cat-file", "-e", "--end-of-options", rev+":"+configPath)
	if err := exists.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return map[string]any{}, nil
		}
		return nil, fmt.Errorf("git cat-file -e %s:%s in %s: %w", rev, configPath, dir, err)
	}
	data, err := gitOutput(ctx, dir, "cat-file", "blob", "--end-of-options", rev+":"+configPath)
	if err != nil {
		return nil, err
	}
	config := map[string]any{}
	if _, err := toml.Decode(string(data), &config); err != nil {
		return nil, nil
	}
	return config, nil
}

// gitOutput runs git in dir and returns its standard output.
func gitOutput(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git %s in %s: %w", strings.Join(args, " "), dir, err)
	}
	return stdout.Bytes(), nil
}

// nulPaths splits git's -z path list.
func nulPaths(out []byte) []string {
	var paths []string
	for _, p := range strings.Split(string(out), "\x00") {
		if p != "" {
			paths = append(paths, p)
		}
	}
	return paths
}

// commitSHA matches an abbreviated or full git object name: SHA-1 or SHA-256,
// lowercase hex.
var commitSHA = regexp.MustCompile(`^[0-9a-f]{7,64}$`)

// IsCommitSHA reports whether s is a hex commit SHA, safe to hand to git.
func IsCommitSHA(s string) bool {
	return commitSHA.MatchString(s)
}

// Invalidates reports whether a change to a repository path, in git's
// slash form, makes proof of kind stale, given facts about the two
// commits.
//   - Markdown and .polaris/brain/ never do.
//   - For screenshots, videos and perf, which show what the app does and
//     how fast, neither do test files, lint and format config, flows,
//     project skills, todos.md, or a config.toml whose proof sections are
//     unchanged: none of them changes the app as built and flown.
//   - For test results and the other kinds, the pilot's own commits don't:
//     .polaris/proof/ and the feature map.
func Invalidates(kind Kind, p string, facts Facts) bool {
	if isProseOnlyPath(p) {
		return false
	}
	if isVisual(kind) {
		return !isTestPath(p, facts.Packages) && !isCheckConfigPath(p) && !isAppNeutralPolarisPath(p, facts)
	}
	return !strings.HasPrefix(p, ".polaris/proof/") && (facts.FeatureMap == "" || p != facts.FeatureMap)
}

// isVisual reports the kinds that show the app running: screenshots,
// videos and perf.
func isVisual(kind Kind) bool {
	return kind == KindScreenshot || kind == KindVideo || kind == KindPerf
}

// isAppNeutralPolarisPath reports a .polaris/ path that cannot change the
// app a pilot or profiler runs: flows, project skills, todos.md, and
// config.toml while its proof sections are unchanged.
func isAppNeutralPolarisPath(p string, facts Facts) bool {
	switch {
	case strings.HasPrefix(p, ".polaris/proof/flows/"), strings.HasPrefix(p, ".polaris/skills/"), p == ".polaris/todos.md":
		return true
	case p == configPath:
		return !facts.ProofConfigChanged
	}
	return false
}

// isProseOnlyPath reports whether a repository path is documentation or
// brain content, which cannot invalidate any proof.
func isProseOnlyPath(p string) bool {
	return strings.HasSuffix(strings.ToLower(p), ".md") || strings.HasPrefix(p, ".polaris/brain/")
}

// isTestPath reports a test file by its language's convention:
//   - Go's _test.go, and TypeScript's .test and .spec files;
//   - Swift's *Tests.swift inside a folder named *Tests, Xcode's test
//     targets (AppTests/);
//   - anything under __tests__/;
//   - anything under a tests/ or Tests/ folder at the top level or in a
//     package's folder, one of packages. A tests folder elsewhere, such
//     as a route under app/, is app code.
func isTestPath(p string, packages map[string]bool) bool {
	base := path.Base(p)
	for _, suffix := range []string{"_test.go", ".test.ts", ".test.tsx", ".spec.ts", ".spec.tsx"} {
		if strings.HasSuffix(base, suffix) {
			return true
		}
	}
	dirs := strings.Split(p, "/")
	dirs = dirs[:len(dirs)-1]
	if strings.HasSuffix(base, "Tests.swift") && slices.ContainsFunc(dirs, func(dir string) bool { return strings.HasSuffix(dir, "Tests") }) {
		return true
	}
	for i, dir := range dirs {
		switch {
		case dir == "__tests__":
			return true
		case dir == "tests" || dir == "Tests":
			if i == 0 || packages[strings.Join(dirs[:i], "/")] {
				return true
			}
		}
	}
	return false
}

// inNestedTestsFolder reports a path under a tests/ or Tests/ folder below
// the top level, which is tests only in a package's folder.
func inNestedTestsFolder(p string) bool {
	dirs := strings.Split(p, "/")
	return slices.ContainsFunc(dirs[1:max(len(dirs)-1, 1)], func(dir string) bool { return dir == "tests" || dir == "Tests" })
}

// isCheckConfigPath reports a lint or format config: swift-format,
// SwiftLint, eslint, oxlint and golangci-lint.
func isCheckConfigPath(p string) bool {
	base := path.Base(p)
	switch base {
	case ".swift-format", ".swiftlint.yml", ".swiftlint.yaml", ".oxlintrc.json":
		return true
	}
	return strings.HasPrefix(base, ".eslintrc") || strings.HasPrefix(base, ".golangci.")
}
