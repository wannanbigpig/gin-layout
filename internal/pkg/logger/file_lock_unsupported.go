//go:build !darwin && !dragonfly && !freebsd && !linux && !netbsd && !openbsd && !windows

package logger

import (
	"errors"
	"os"
)

// tryLockLogFile 返回当前平台缺少安全文件锁的错误。
func tryLockLogFile(_ *os.File) (bool, error) {
	return false, errors.ErrUnsupported
}
