package dispatcher

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/angelocarasig/polaris/enforce"
	"github.com/angelocarasig/polaris/internal/filex"
)

// enforcedSettings takes any --settings out of the user's [agents.claude]
// args and returns the other args and the one --settings value a session
// gets: the user's settings with the enforcement hooks merged in. A second
// --settings could replace the hooks, so the user's never goes on its own.
func enforcedSettings(args []string, polarisBin string) ([]string, string, error) {
	rest := make([]string, 0, len(args))
	var user []string
	for i := 0; i < len(args); i++ {
		switch arg := args[i]; {
		case arg == "--settings":
			if i+1 >= len(args) {
				return nil, "", errors.New("[agents.claude] args: --settings has no value")
			}
			user = append(user, args[i+1])
			i++
		case strings.HasPrefix(arg, "--settings="):
			user = append(user, strings.TrimPrefix(arg, "--settings="))
		default:
			rest = append(rest, arg)
		}
	}
	if len(user) > 1 {
		return nil, "", errors.New("[agents.claude] args: --settings is given more than once; merge them into one")
	}

	base := "{}"
	if len(user) == 1 {
		loaded, err := loadSettings(user[0])
		if err != nil {
			return nil, "", fmt.Errorf("[agents.claude] args --settings: %w", err)
		}
		base = loaded
	}
	merged, err := enforce.MergeSettings(base, polarisBin)
	if err != nil {
		return nil, "", fmt.Errorf("[agents.claude] args --settings: %w", err)
	}
	return rest, merged, nil
}

// loadSettings reads a --settings value as Claude Code does: a JSON object,
// or the path of a file holding one.
func loadSettings(value string) (string, error) {
	if strings.HasPrefix(strings.TrimSpace(value), "{") {
		return value, nil
	}
	data, err := os.ReadFile(filex.ExpandHome(value))
	if err != nil {
		return "", fmt.Errorf("read settings file: %w", err)
	}
	return string(data), nil
}
