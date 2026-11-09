package config

import (
	"fmt"
	"path"
	"regexp"
	"strings"
)

// normalizeEnforce trims [enforce] commands and their globs, turns off a
// command whose glob is malformed, and drops each ratchet pattern that
// cannot be counted, each with a warning, so one bad entry does not turn
// the others off.
func normalizeEnforce(enforce *EnforceConfig, diagnostics *[]ConfigDiagnostic) {
	enforce.Format = strings.TrimSpace(enforce.Format)
	enforce.Lint = strings.TrimSpace(enforce.Lint)
	normalizeCommandGlob(diagnostics, "format", &enforce.Format, &enforce.FormatGlob)
	normalizeCommandGlob(diagnostics, "lint", &enforce.Lint, &enforce.LintGlob)

	kept := make([]RatchetPattern, 0, len(enforce.Ratchet))
	seen := make(map[string]bool, len(enforce.Ratchet))
	for i, p := range enforce.Ratchet {
		p.Name = strings.TrimSpace(p.Name)
		p.Glob = strings.TrimSpace(p.Glob)
		problem := ratchetPatternProblem(p, seen)
		if problem != "" {
			label := fmt.Sprintf("enforce.ratchet[%d]", i)
			if p.Name != "" {
				label += fmt.Sprintf(" %q:", p.Name)
			}
			*diagnostics = append(*diagnostics, ConfigDiagnostic{
				FieldPath: "enforce.ratchet",
				Message:   label + " " + problem + "; pattern ignored",
				Severity:  DiagnosticSeverityWarning,
				Fix:       "Give each [[enforce.ratchet]] a unique name, a Go regular expression in pattern, and a glob such as \"*.swift\".",
				Code:      DiagnosticCodeEnforceRatchetInvalid,
			})
			continue
		}
		seen[p.Name] = true
		kept = append(kept, p)
	}
	enforce.Ratchet = kept

	exts := make([]string, 0, len(enforce.SourceExtensions))
	for _, ext := range enforce.SourceExtensions {
		ext = strings.ToLower(strings.TrimSpace(ext))
		if ext == "" || ext == "." {
			continue
		}
		if !strings.HasPrefix(ext, ".") {
			ext = "." + ext
		}
		exts = append(exts, ext)
	}
	enforce.SourceExtensions = exts
}

// normalizeCommandGlob trims a command's glob. A malformed glob turns the
// command off: running it on every file instead could fail on files it was
// never meant for.
func normalizeCommandGlob(diagnostics *[]ConfigDiagnostic, name string, command, glob *string) {
	*glob = strings.TrimSpace(*glob)
	if *glob == "" {
		return
	}
	if _, err := path.Match(*glob, ""); err == nil {
		return
	}
	field := "enforce." + name + "_glob"
	*diagnostics = append(*diagnostics, ConfigDiagnostic{
		FieldPath: field,
		Message:   fmt.Sprintf("%s %q is malformed; %s ignored", field, *glob, name),
		Severity:  DiagnosticSeverityWarning,
		Fix:       fmt.Sprintf("Set %s to a glob such as \"*.swift\" or \"App/**/*.swift\", or remove it to run %s on every file.", field, name),
		Code:      DiagnosticCodeEnforceGlobInvalid,
	})
	*command = ""
}

// ratchetPatternProblem says why p cannot be counted, or "" when it can.
func ratchetPatternProblem(p RatchetPattern, seen map[string]bool) string {
	switch {
	case p.Name == "":
		return "has no name"
	case seen[p.Name]:
		return "name already used"
	case p.Pattern == "":
		return "has no pattern"
	case p.Glob == "":
		return "has no glob"
	}
	if _, err := regexp.Compile(p.Pattern); err != nil {
		return fmt.Sprintf("pattern %q is not a valid regular expression", p.Pattern)
	}
	if _, err := path.Match(p.Glob, ""); err != nil {
		return fmt.Sprintf("glob %q is malformed", p.Glob)
	}
	return ""
}
