package main

// exitCodeError is a command failure with its own process exit status,
// for a command whose callers tell outcomes apart by it, such as
// `sim acquire --wait` exiting 3 while still queued.
type exitCodeError struct {
	code int
	msg  string
}

func (e exitCodeError) Error() string { return e.msg }

// ExitCode is the status the process exits with.
func (e exitCodeError) ExitCode() int { return e.code }
