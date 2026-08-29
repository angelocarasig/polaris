//go:build darwin || linux

package loop

import "syscall"

func acquireFileLock(fd uintptr) error {
	return syscall.Flock(int(fd), syscall.LOCK_EX)
}

// tryAcquireFileLock takes the lock if it is free, reporting whether it did.
func tryAcquireFileLock(fd uintptr) (bool, error) {
	err := syscall.Flock(int(fd), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == syscall.EWOULDBLOCK {
		return false, nil
	}
	return err == nil, err
}

func releaseFileLock(fd uintptr) error {
	return syscall.Flock(int(fd), syscall.LOCK_UN)
}
