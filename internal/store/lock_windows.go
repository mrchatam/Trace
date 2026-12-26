//go:build windows

package store

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

var lockOverlapped windows.Overlapped

// tryLock attempts a non-blocking exclusive LockFileEx. locked=false with
// err=nil means another process holds it (retry within wait budget).
func tryLock(f *os.File) (bool, error) {
	err := windows.LockFileEx(
		windows.Handle(f.Fd()),
		windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY,
		0, 1, 0, &lockOverlapped,
	)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return false, nil
	}
	return false, err
}

func unlock(f *os.File) {
	_ = windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, &lockOverlapped)
}
