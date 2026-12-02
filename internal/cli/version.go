package cli

import (
	"runtime/debug"
	"strings"
)

const fallbackVersion = "dev"

// currentVersion resolves the printed version from the embedded VERSION
// contents, then the module build info, then fallbackVersion.
func currentVersion(canonicalVersion string) string {
	if version := normalizeVersion(canonicalVersion); version != "" {
		return version
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return fallbackVersion
	}
	if version := normalizeVersion(info.Main.Version); version != "" {
		return version
	}
	return fallbackVersion
}

func normalizeVersion(version string) string {
	version = strings.TrimSpace(version)
	switch version {
	case "", "devel", "(devel)", "unknown":
		return ""
	default:
		return version
	}
}
