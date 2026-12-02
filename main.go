package main

import (
	"os"

	"github.com/angelocarasig/polaris/internal/cli"
)

func main() {
	os.Exit(cli.Main(cli.Build{Version: canonicalVersion, UI: uiClientFS()}))
}
