package mise

import (
	"github.com/angelocarasig/polaris/internal/jsonx"
)

func writeBriefAtomic(path string, brief Brief) error {
	return jsonx.WriteJSONIndented(path, brief)
}
