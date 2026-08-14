//go:build linux

package procx

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// processStart reads the process's start time from /proc/<pid>/stat: field
// 22, in clock ticks since boot.
func processStart(pid int) (string, error) {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return "", err
	}
	// The command name, field 2, is in parentheses and may hold spaces, so
	// the fields are counted from the last closing parenthesis, at field 3.
	end := strings.LastIndexByte(string(data), ')')
	if end < 0 {
		return "", fmt.Errorf("parse /proc/%d/stat: no command name", pid)
	}
	fields := strings.Fields(string(data[end+1:]))
	const startField = 22 - 3
	if len(fields) <= startField {
		return "", fmt.Errorf("parse /proc/%d/stat: %d fields after the command name", pid, len(fields))
	}
	return fields[startField], nil
}
