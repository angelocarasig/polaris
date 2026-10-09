package skills_test

import (
	"os"
	"strings"
	"testing"
)

// TestScribeAndChronicleContracts pins the scribe and the chronicler. The
// scribe fixes only the docs the change made wrong, where they live, and
// creates no doc file the ticket did not ask for. The chronicler climbs the
// ladder (architecture, type, a lint rule naming the root cause and the
// fix, a test, prose last), proves each check fails on this ticket's real
// example, blocks new occurrences first, and files existing ones as one
// backlog cleanup issue. Neither writes a project brain.
func TestScribeAndChronicleContracts(t *testing.T) {
	want := map[string][]string{
		"scribe/SKILL.md": {
			"made wrong or incomplete", "where they already live",
			"**Never create a doc file the ticket did not ask for.**",
			"--kind docs", "--meta-json", "No docs impact: ",
			`R="$(dirname "$POLARIS_BRIEF")/report.md"`, `polaris agent report --summary "$R"`,
		},
		"chronicle/SKILL.md": {
			"`corrections.md`",
			"1. **Architecture or an API change**", "2. **A type**",
			"3. **A lint rule whose error names the root cause and the fix**", "4. **A test**",
			"5. **Prose, last**",
			"`[enforce] ratchet`", "SwiftLint", "`swift-format`", "eslint",
			"**Prove each new check fails on a real example from this ticket**",
			`AT="$(polaris skills path test)/scripts/at-commit.sh"`,
			`"$AT" --commit <commit with the mistake> --copy <the rule's config file> -- <the check, word by word>`,
			"**Block new occurrences first**",
			"polaris issue create", "--backlog", "--label polaris", "--wait",
			"one cleanup issue", "never edit product code",
			`R="$(dirname "$POLARIS_BRIEF")/report.md"`, `polaris agent report --summary "$R"`,
		},
		"NOTICE.md": {"`chronicle`: `correct`"},
	}
	for path, needles := range want {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		for _, needle := range needles {
			if !strings.Contains(string(data), needle) {
				t.Errorf("%s no longer contains %q", path, needle)
			}
		}
	}
	for _, path := range []string{"scribe/SKILL.md", "chronicle/SKILL.md", "drive/SKILL.md"} {
		data, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(data), ".polaris/brain") {
			t.Errorf("%s still sends agents to a project brain", path)
		}
	}
}
