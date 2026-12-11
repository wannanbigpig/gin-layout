package logger

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
)

// fileLeases 按规范路径共享本进程持有的文件租约，引用包含已准备、未提交的日志输出。
var fileLeases = struct {
	sync.Mutex
	byPath map[string]*fileLease
}{byPath: make(map[string]*fileLease)}

// fileLease 关联进程间锁和进程内唯一写入同一路径的轮转输出。
type fileLease struct {
	path string   // 不解析轮转产生的文件软链接，锁始终使用配置中的基础路径
	file *os.File // 文件描述符关闭或进程退出时释放系统锁
	refs int      // 由 fileLeases 锁保护，归零时关闭描述符

	mu     sync.Mutex  // 串行写入、切换及关闭轮转输出
	active *fileOutput // 已提交并可写入的输出，空表示尚未激活或已关闭
}

// acquireFileLease 取得日志文件的进程租约，另一进程占用时返回规范路径和 nil 租约。
func acquireFileLease(filename string) (path string, lease *fileLease, err error) {
	path, err = filepath.Abs(filename)
	if err != nil {
		return "", nil, err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", nil, err
	}
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return "", nil, err
	}
	path = filepath.Join(dir, filepath.Base(path))

	fileLeases.Lock()
	defer fileLeases.Unlock()
	if lease := fileLeases.byPath[path]; lease != nil {
		lease.refs++
		return path, lease, nil
	}
	// 锁文件名独立于日志库的备份通配符。保留该文件，防止其他进程锁定新 inode。
	file, err := os.OpenFile(path+"_process_lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return "", nil, err
	}
	locked, err := tryLockLogFile(file)
	if err != nil || !locked {
		return path, nil, errors.Join(err, file.Close())
	}
	lease = &fileLease{path: path, file: file, refs: 1}
	fileLeases.byPath[path] = lease
	return path, lease, nil
}

// release 归还一次租约引用，最后一个引用释放跨进程的文件锁。
func (l *fileLease) release() error {
	fileLeases.Lock()
	defer fileLeases.Unlock()
	l.refs--
	if l.refs != 0 {
		return nil
	}
	delete(fileLeases.byPath, l.path)
	return l.file.Close()
}

// fileOutput 持有一套文件轮转配置，在激活前不会写入日志文件。
type fileOutput struct {
	lease    *fileLease     // 共享的进程租约及写入锁
	writer   io.WriteCloser // 轮转器，已替换或已关闭后置空
	released bool           // 记录该输出是否已归还租约，受 lease.mu 保护
}

// activate 在发布 core 前关闭同一路径的旧轮转器，避免两套轮转状态同时写同一个文件。
func (w *fileOutput) activate() {
	l := w.lease
	l.mu.Lock()
	defer l.mu.Unlock()
	if old := l.active; old != nil {
		_ = old.writer.Close()
		old.writer = nil
	}
	l.active = w
}

// Write 始终使用租约的当前输出，迟到的旧 core 也不会重新打开已关闭的轮转器。
func (w *fileOutput) Write(p []byte) (int, error) {
	l := w.lease
	l.mu.Lock()
	if current := l.active; current != nil {
		defer l.mu.Unlock()
		return current.writer.Write(p)
	}
	l.mu.Unlock()
	return os.Stderr.Write(p)
}

// Close 关闭自己的轮转器并归还租约，已激活的其他输出可继续写入。
func (w *fileOutput) Close() error {
	l := w.lease
	l.mu.Lock()
	if w.released {
		l.mu.Unlock()
		return nil
	}
	w.released = true
	var err error
	if w.writer != nil {
		err = w.writer.Close()
		w.writer = nil
	}
	if l.active == w {
		l.active = nil
	}
	l.mu.Unlock()
	return errors.Join(err, l.release())
}
