//go:build windows

package job

import "os"

// signalOf is false: Windows processes are not ended by signals.
func signalOf(*os.ProcessState) (int, bool) { return 0, false }
