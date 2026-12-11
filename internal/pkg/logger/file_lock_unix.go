//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package logger

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// tryLockLogFile 非阻塞获取文件独占锁，已有持有者时返回 false。
func tryLockLogFile(file *os.File) (bool, error) {
	for {
		err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if errors.Is(err, unix.EWOULDBLOCK) {
			return false, nil
		}
		return err == nil, err
	}
}
