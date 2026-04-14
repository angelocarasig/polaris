package skill

import (
	"bytes"
	"fmt"

	"gopkg.in/yaml.v3"
)

// Frontmatter is the parsed YAML header from a SKILL.md file.
type Frontmatter struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
	Model       string `yaml:"model,omitempty"`
	Schedule    string `yaml:"schedule,omitempty"`
	// StageKind is the skill's delivery role: work, proof, revise, land or
	// resolve. A skill with a stage kind but no schedule is a registered
	// stage that only the reducer adds; the scheduler never sees it.
	StageKind string `yaml:"stage_kind,omitempty"`
}

// stageKinds lists the allowed stage_kind values. They mirror
// state.StageKind.
var stageKinds = map[string]struct{}{
	"work":    {},
	"proof":   {},
	"revise":  {},
	"land":    {},
	"resolve": {},
}

// IsTaskType returns true if this skill has schedule frontmatter, meaning the
// scheduler may schedule it.
func (f Frontmatter) IsTaskType() bool { return f.Schedule != "" }

// IsRegistered returns true if this skill is a valid stage task type: it has
// schedule frontmatter or a stage_kind.
func (f Frontmatter) IsRegistered() bool { return f.IsTaskType() || f.StageKind != "" }

func validateStageKind(kind string) error {
	if kind == "" {
		return nil
	}
	if _, ok := stageKinds[kind]; !ok {
		return fmt.Errorf("invalid stage_kind %q: want work, proof, revise, land or resolve", kind)
	}
	return nil
}

var frontmatterSep = []byte("---")

// ParseFrontmatter extracts YAML frontmatter from markdown content.
// Returns parsed metadata, the body (content after closing ---), and any error.
// If no frontmatter is found, returns zero Frontmatter and full content as body.
func ParseFrontmatter(content []byte) (Frontmatter, []byte, error) {
	trimmed := bytes.TrimLeft(content, " \t\r\n")
	if !bytes.HasPrefix(trimmed, frontmatterSep) {
		return Frontmatter{}, content, nil
	}

	// Find closing ---
	afterOpen := trimmed[len(frontmatterSep):]
	// Skip the rest of the opening --- line
	if idx := bytes.IndexByte(afterOpen, '\n'); idx >= 0 {
		afterOpen = afterOpen[idx+1:]
	} else {
		// Only --- with nothing after it
		return Frontmatter{}, content, nil
	}

	closeIdx := bytes.Index(afterOpen, frontmatterSep)
	if closeIdx < 0 {
		return Frontmatter{}, content, nil
	}

	yamlBlock := afterOpen[:closeIdx]
	body := afterOpen[closeIdx+len(frontmatterSep):]
	// Skip the rest of the closing --- line
	if idx := bytes.IndexByte(body, '\n'); idx >= 0 {
		body = body[idx+1:]
	} else {
		body = nil
	}

	var fm Frontmatter
	if err := yaml.Unmarshal(yamlBlock, &fm); err != nil {
		return Frontmatter{}, nil, fmt.Errorf("parse frontmatter: %w", err)
	}
	if err := validateStageKind(fm.StageKind); err != nil {
		return Frontmatter{}, nil, fmt.Errorf("parse frontmatter: %w", err)
	}

	return fm, body, nil
}

// StripFrontmatter removes the YAML frontmatter block, returning only the body.
func StripFrontmatter(content []byte) []byte {
	_, body, err := ParseFrontmatter(content)
	if err != nil {
		return content
	}
	return body
}
