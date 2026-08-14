//go:build !darwin && !linux && !windows

package procx

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

// processStart asks ps for the process's start time, to the second.
func processStart(pid int) (string, error) {
	out, err := exec.Command("ps", "-o", "lstart=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return "", err
	}
	start := strings.TrimSpace(string(out))
	if start == "" {
		return "", fmt.Errorf("process %d not found", pid)
	}
	return start, nil
}
