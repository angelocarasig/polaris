package enforce

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/filex"
)

// Ratchet keeps quick fixes from growing: it counts each pattern in the
// working tree and fails when a count is higher than at the base commit.
// Existing occurrences are tolerated; new ones are not.
type Ratchet struct {
	Patterns []config.RatchetPattern
	// Dir is the git working tree counted now.
	Dir string
	// BaselinePath stores the base commit's counts, so they are read from
	// git once per base commit and pattern.
	BaselinePath string
}

// Report is one ratchet run against a base commit.
type Report struct {
	BaseSHA string
	Results []Result
}

// Result is one pattern's count at the base commit and now.
type Result struct {
	Name          string
	Base, Current int
	// Rose lists the files whose count went up, by path.
	Rose []FileRise
}

// FileRise is a file with more matches now than at the base commit. Lines
// are all the file's matching lines, since a count cannot tell which match
// is new.
type FileRise struct {
	Path          string
	Base, Current int
	Lines         []int
}

// Failed reports whether any pattern's count went up.
func (r Report) Failed() bool {
	for _, res := range r.Results {
		if res.Current > res.Base {
			return true
		}
	}
	return false
}

// Write prints each pattern's counts and, for one that rose, where.
func (r Report) Write(w io.Writer) {
	for _, res := range r.Results {
		status := "ok"
		if res.Current > res.Base {
			status = "rose"
		}
		fmt.Fprintf(w, "%s: %d -> %d %s\n", res.Name, res.Base, res.Current, status)
		for _, rise := range res.Rose {
			for _, line := range rise.Lines {
				fmt.Fprintf(w, "  %s:%d\n", rise.Path, line)
			}
		}
	}
}

// Check counts every pattern at baseSHA and in the working tree.
func (r Ratchet) Check(ctx context.Context, baseSHA string) (Report, error) {
	patterns, err := compilePatterns(r.Patterns)
	if err != nil {
		return Report{}, err
	}
	stored, err := readBaseline(r.BaselinePath)
	if err != nil {
		return Report{}, err
	}
	base, err := r.baseCounts(ctx, baseSHA, patterns, stored)
	if err != nil {
		return Report{}, err
	}

	files, err := workingFiles(ctx, r.Dir, anyGlob(patterns))
	if err != nil {
		return Report{}, err
	}
	current := countFiles(patterns, files)
	contents := make(map[string][]byte, len(files))
	for _, f := range files {
		contents[f.Path] = f.Content
	}

	report := Report{BaseSHA: baseSHA}
	for _, p := range patterns {
		res := Result{Name: p.Name, Base: total(base[p.Name]), Current: total(current[p.Name])}
		for _, file := range slices.Sorted(maps.Keys(current[p.Name])) {
			now, was := current[p.Name][file], base[p.Name][file]
			if now > was {
				res.Rose = append(res.Rose, FileRise{Path: file, Base: was, Current: now, Lines: matchLines(p.re, contents[file])})
			}
		}
		report.Results = append(report.Results, res)
	}
	return report, nil
}

// CountAt counts each pattern at commit sha of the repository in dir, by
// name, as the ratchet counts a base commit.
func CountAt(ctx context.Context, dir, sha string, patterns []config.RatchetPattern) (map[string]int, error) {
	compiled, err := compilePatterns(patterns)
	if err != nil {
		return nil, err
	}
	files, err := commitFiles(ctx, dir, sha, anyGlob(compiled))
	if err != nil {
		return nil, err
	}
	totals := make(map[string]int, len(compiled))
	for name, perFile := range countFiles(compiled, files) {
		totals[name] = total(perFile)
	}
	return totals, nil
}

// baseCounts returns each pattern's per-file counts at baseSHA, from the
// stored baseline when it holds the same pattern and glob, else from git,
// storing what it counted.
func (r Ratchet) baseCounts(ctx context.Context, baseSHA string, patterns []compiledPattern, stored baselineFile) (map[string]map[string]int, error) {
	entries := stored.Baselines[baseSHA]
	counts := make(map[string]map[string]int, len(patterns))
	var missing []compiledPattern
	for _, p := range patterns {
		entry, ok := entries[p.Name]
		if ok && entry.Pattern == p.Pattern && entry.Glob == p.Glob {
			counts[p.Name] = entry.Files
			continue
		}
		missing = append(missing, p)
	}
	if len(missing) == 0 {
		return counts, nil
	}

	files, err := commitFiles(ctx, r.Dir, baseSHA, anyGlob(missing))
	if err != nil {
		return nil, err
	}
	if entries == nil {
		entries = map[string]baselineEntry{}
	}
	for name, perFile := range countFiles(missing, files) {
		counts[name] = perFile
	}
	for _, p := range missing {
		entries[p.Name] = baselineEntry{Pattern: p.Pattern, Glob: p.Glob, Files: counts[p.Name]}
	}
	if stored.Baselines == nil {
		stored.Baselines = map[string]map[string]baselineEntry{}
	}
	stored.Baselines[baseSHA] = entries
	return counts, writeBaseline(r.BaselinePath, stored)
}

// baselineFile is ratchet.json: per base commit, per pattern name, the
// pattern counted and its per-file counts.
type baselineFile struct {
	Baselines map[string]map[string]baselineEntry `json:"baselines"`
}

type baselineEntry struct {
	Pattern string         `json:"pattern"`
	Glob    string         `json:"glob"`
	Files   map[string]int `json:"files"`
}

func readBaseline(p string) (baselineFile, error) {
	data, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return baselineFile{}, nil
	}
	if err != nil {
		return baselineFile{}, fmt.Errorf("read ratchet baseline: %w", err)
	}
	var b baselineFile
	if err := json.Unmarshal(data, &b); err != nil {
		return baselineFile{}, fmt.Errorf("ratchet baseline %s is not valid JSON: %w", p, err)
	}
	return b, nil
}

func writeBaseline(p string, b baselineFile) error {
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return fmt.Errorf("encode ratchet baseline: %w", err)
	}
	if err := filex.WriteFileAtomic(p, append(data, '\n')); err != nil {
		return fmt.Errorf("write ratchet baseline: %w", err)
	}
	return nil
}

type compiledPattern struct {
	config.RatchetPattern
	re *regexp.Regexp
}

// compilePatterns compiles each pattern in multi-line mode, so ^ and $
// match at line breaks.
func compilePatterns(patterns []config.RatchetPattern) ([]compiledPattern, error) {
	out := make([]compiledPattern, 0, len(patterns))
	for _, p := range patterns {
		re, err := regexp.Compile("(?m)" + p.Pattern)
		if err != nil {
			return nil, fmt.Errorf("ratchet pattern %q: %w", p.Name, err)
		}
		out = append(out, compiledPattern{RatchetPattern: p, re: re})
	}
	return out, nil
}

type sourceFile struct {
	Path    string
	Content []byte
}

// countFiles counts each pattern's matches per file, keeping files with at
// least one. Every pattern gets a map, empty when nothing matched.
func countFiles(patterns []compiledPattern, files []sourceFile) map[string]map[string]int {
	counts := make(map[string]map[string]int, len(patterns))
	for _, p := range patterns {
		perFile := map[string]int{}
		for _, f := range files {
			if !globMatch(p.Glob, f.Path) {
				continue
			}
			if n := len(p.re.FindAllIndex(f.Content, -1)); n > 0 {
				perFile[f.Path] = n
			}
		}
		counts[p.Name] = perFile
	}
	return counts
}

// globMatch matches a glob without a slash against the file name, and one
// with a slash against the slash-separated relative path, segment by
// segment. A ** segment matches any number of directories, none included;
// other segments follow path.Match.
func globMatch(glob, file string) bool {
	if !strings.Contains(glob, "/") {
		ok, err := path.Match(glob, path.Base(file))
		return err == nil && ok
	}
	return matchSegments(strings.Split(glob, "/"), strings.Split(file, "/"))
}

func matchSegments(glob, file []string) bool {
	for len(glob) > 0 {
		if glob[0] == "**" {
			for skip := 0; skip <= len(file); skip++ {
				if matchSegments(glob[1:], file[skip:]) {
					return true
				}
			}
			return false
		}
		if len(file) == 0 {
			return false
		}
		if ok, err := path.Match(glob[0], file[0]); err != nil || !ok {
			return false
		}
		glob, file = glob[1:], file[1:]
	}
	return len(file) == 0
}

func anyGlob(patterns []compiledPattern) func(string) bool {
	return func(file string) bool {
		for _, p := range patterns {
			if globMatch(p.Glob, file) {
				return true
			}
		}
		return false
	}
}

// matchLines lists the 1-based lines on which re matches content.
func matchLines(re *regexp.Regexp, content []byte) []int {
	var lines []int
	for _, loc := range re.FindAllIndex(content, -1) {
		line := bytes.Count(content[:loc[0]], []byte("\n")) + 1
		if len(lines) == 0 || lines[len(lines)-1] != line {
			lines = append(lines, line)
		}
	}
	return lines
}

func total(perFile map[string]int) int {
	n := 0
	for _, c := range perFile {
		n += c
	}
	return n
}
