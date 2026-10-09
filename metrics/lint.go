package metrics

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"strings"

	"github.com/BurntSushi/toml"
	"gopkg.in/yaml.v3"

	"github.com/angelocarasig/polaris/config"
)

// ruleSource is one kind of lint config: the file names that hold it,
// anywhere in the tree, and how many rules a file turns on.
type ruleSource struct {
	name  string
	files []string
	count func(content []byte) (int, error)
}

// ruleSources are the lint configs counted, in the report's order. Rules a
// tool runs by default are not counted, only those a config chose: they
// are the ones a chronicler adds. Not read: eslint's JavaScript flat
// config, and JSON with comments.
var ruleSources = []ruleSource{
	{name: "swift-format", files: []string{".swift-format"}, count: jsonRules},
	{name: "swiftlint", files: []string{".swiftlint.yml", ".swiftlint.yaml"}, count: swiftlintRules},
	{name: "eslint/oxlint", files: []string{".eslintrc.json", ".eslintrc", ".oxlintrc.json"}, count: jsonRules},
	{name: "golangci-lint", files: []string{".golangci.yml", ".golangci.yaml"}, count: golangciRules},
	{name: "ratchet", files: []string{".polaris/config.toml"}, count: ratchetRules},
}

// LintRules counts, at commit sha, the rules each lint config in the tree
// turns on, for the configs present, in ruleSources' order. The ratchet
// counts the [enforce] ratchet patterns of the project's Polaris config:
// the default seeds when it sets none.
func LintRules(ctx context.Context, dir, sha string) ([]SourceCount, error) {
	listing, err := gitOut(ctx, dir, "ls-tree", "-r", "--name-only", sha)
	if err != nil {
		return nil, err
	}
	paths := strings.Split(strings.TrimSpace(listing), "\n")
	out := []SourceCount{}
	for _, source := range ruleSources {
		found := false
		total := 0
		for _, p := range paths {
			if !source.holds(p) {
				continue
			}
			content, ok, err := fileAt(ctx, dir, sha, p)
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
			n, err := source.count(content)
			if err != nil {
				return nil, fmt.Errorf("%s at %s: %w", p, short(sha), err)
			}
			found = true
			total += n
		}
		if found {
			out = append(out, SourceCount{Source: source.name, Count: total})
		}
	}
	return out, nil
}

// holds reports whether the file at p is one of the source's configs: the
// Polaris config only at the top, the others in any folder.
func (s ruleSource) holds(p string) bool {
	for _, f := range s.files {
		if strings.Contains(f, "/") {
			if p == f {
				return true
			}
		} else if path.Base(p) == f {
			return true
		}
	}
	return false
}

// jsonRules counts the rules a JSON config's "rules" object turns on: any
// value but false, "off" or 0, alone or first in an array.
func jsonRules(content []byte) (int, error) {
	var doc struct {
		Rules map[string]any `json:"rules"`
	}
	if err := json.Unmarshal(content, &doc); err != nil {
		return 0, err
	}
	n := 0
	for _, value := range doc.Rules {
		if list, ok := value.([]any); ok && len(list) > 0 {
			value = list[0]
		}
		switch v := value.(type) {
		case bool:
			if v {
				n++
			}
		case string:
			if v != "off" {
				n++
			}
		case float64:
			if v != 0 {
				n++
			}
		default:
			n++
		}
	}
	return n, nil
}

// swiftlintRules counts the rules a SwiftLint config chooses: its only_rules
// when set, else its opt-in and analyzer rules, plus its custom rules.
func swiftlintRules(content []byte) (int, error) {
	var doc struct {
		OnlyRules     []string       `yaml:"only_rules"`
		OptInRules    []string       `yaml:"opt_in_rules"`
		AnalyzerRules []string       `yaml:"analyzer_rules"`
		CustomRules   map[string]any `yaml:"custom_rules"`
	}
	if err := yaml.Unmarshal(content, &doc); err != nil {
		return 0, err
	}
	if len(doc.OnlyRules) > 0 {
		return len(doc.OnlyRules) + len(doc.CustomRules), nil
	}
	return len(doc.OptInRules) + len(doc.AnalyzerRules) + len(doc.CustomRules), nil
}

// golangciRules counts the linters a golangci-lint config enables.
func golangciRules(content []byte) (int, error) {
	var doc struct {
		Linters struct {
			Enable []string `yaml:"enable"`
		} `yaml:"linters"`
	}
	if err := yaml.Unmarshal(content, &doc); err != nil {
		return 0, err
	}
	return len(doc.Linters.Enable), nil
}

// ratchetRules counts a Polaris config's [enforce] ratchet patterns: the
// default seeds when it sets none.
func ratchetRules(content []byte) (int, error) {
	var doc struct {
		Enforce struct {
			Ratchet *[]map[string]any `toml:"ratchet"`
		} `toml:"enforce"`
	}
	if _, err := toml.Decode(string(content), &doc); err != nil {
		return 0, err
	}
	if doc.Enforce.Ratchet == nil {
		return len(config.DefaultRatchetPatterns()), nil
	}
	return len(*doc.Enforce.Ratchet), nil
}
