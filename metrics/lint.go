package metrics

import (
	"bytes"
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
// are the ones a chronicler adds. eslint and oxlint JSON may hold comments
// and trailing commas, as both tools accept; eslint's JavaScript flat
// config is not read.
var ruleSources = []ruleSource{
	{name: "swift-format", files: []string{".swift-format"}, count: jsonRules},
	{name: "swiftlint", files: []string{".swiftlint.yml", ".swiftlint.yaml"}, count: swiftlintRules},
	{name: "eslint/oxlint", files: []string{".eslintrc.json", ".oxlintrc.json"}, count: jsoncRules},
	{name: "eslint/oxlint", files: []string{".eslintrc.yml", ".eslintrc.yaml", ".eslintrc"}, count: eslintrcRules},
	{name: "golangci-lint", files: []string{".golangci.yml", ".golangci.yaml"}, count: golangciRules},
	{name: "ratchet", files: []string{".polaris/config.toml"}, count: ratchetRules},
}

// LintRules counts, at commit sha, the rules each lint config in the tree
// turns on, for the configs present, in ruleSources' order. The ratchet
// counts the [enforce] ratchet patterns of the project's Polaris config:
// the default seeds when it sets none. A config that does not parse is
// skipped, with a warning naming it; only git failing is an error.
func LintRules(ctx context.Context, dir, sha string) ([]SourceCount, []string, error) {
	listing, err := gitOut(ctx, dir, "ls-tree", "-r", "--name-only", "--end-of-options", sha)
	if err != nil {
		return nil, nil, err
	}
	paths := strings.Split(strings.TrimSpace(listing), "\n")
	out := []SourceCount{}
	var warnings []string
	totals := map[string]int{}
	for _, source := range ruleSources {
		for _, p := range paths {
			if !source.holds(p) {
				continue
			}
			content, ok, err := fileAt(ctx, dir, sha, p)
			if err != nil {
				return nil, nil, err
			}
			if !ok {
				continue
			}
			n, err := source.count(content)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("%s at %s does not parse, skipped: %v", p, short(sha), err))
				continue
			}
			if _, seen := totals[source.name]; !seen {
				out = append(out, SourceCount{Source: source.name})
			}
			totals[source.name] += n
		}
	}
	for i := range out {
		out[i].Count = totals[out[i].Source]
	}
	return out, warnings, nil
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

// jsonRules counts the rules a JSON config's "rules" object turns on.
func jsonRules(content []byte) (int, error) {
	var doc struct {
		Rules map[string]any `json:"rules"`
	}
	if err := json.Unmarshal(content, &doc); err != nil {
		return 0, err
	}
	return rulesOn(doc.Rules), nil
}

// jsoncRules counts the rules in JSON that may hold comments and trailing
// commas.
func jsoncRules(content []byte) (int, error) {
	return jsonRules(stripJSONC(content))
}

// eslintrcRules counts the rules of a YAML .eslintrc. A bare .eslintrc may
// be JSON too, which YAML reads as well; JSON with comments is tried after.
func eslintrcRules(content []byte) (int, error) {
	var doc struct {
		Rules map[string]any `yaml:"rules"`
	}
	if err := yaml.Unmarshal(content, &doc); err != nil {
		if n, jsonErr := jsoncRules(content); jsonErr == nil {
			return n, nil
		}
		return 0, err
	}
	return rulesOn(doc.Rules), nil
}

// rulesOn counts the rules turned on: any value but false, "off" or 0,
// alone or first in an array.
func rulesOn(rules map[string]any) int {
	n := 0
	for _, value := range rules {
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
		case int:
			if v != 0 {
				n++
			}
		default:
			n++
		}
	}
	return n
}

// stripJSONC turns JSON with comments into JSON: it drops // and /* */
// comments and the commas before a closing } or ], leaving strings as
// they are.
func stripJSONC(src []byte) []byte {
	out := make([]byte, 0, len(src))
	inString, escaped := false, false
	for i := 0; i < len(src); i++ {
		c := src[i]
		if inString {
			out = append(out, c)
			switch {
			case escaped:
				escaped = false
			case c == '\\':
				escaped = true
			case c == '"':
				inString = false
			}
			continue
		}
		switch {
		case c == '"':
			inString = true
			out = append(out, c)
		case c == '/' && i+1 < len(src) && src[i+1] == '/':
			for i < len(src) && src[i] != '\n' {
				i++
			}
			out = append(out, '\n')
		case c == '/' && i+1 < len(src) && src[i+1] == '*':
			end := bytes.Index(src[i+2:], []byte("*/"))
			if end < 0 {
				return out
			}
			i += end + 3
		case c == '}' || c == ']':
			// A comma before the close, past any whitespace, goes.
			j := len(out) - 1
			for j >= 0 && (out[j] == ' ' || out[j] == '\t' || out[j] == '\n' || out[j] == '\r') {
				j--
			}
			if j >= 0 && out[j] == ',' {
				out = append(out[:j], out[j+1:]...)
			}
			out = append(out, c)
		default:
			out = append(out, c)
		}
	}
	return out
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
