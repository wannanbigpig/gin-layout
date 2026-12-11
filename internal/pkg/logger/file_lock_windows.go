package logger

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// tryLockLogFile 独占锁定文件起始字节，已有持有者时立即返回 false。
func tryLockLogFile(file *os.File) (bool, error) {
	var offset windows.Overlapped
	err := windows.LockFileEx(windows.Handle(file.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &offset)
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return false, nil
	}
	return err == nil, err
}
