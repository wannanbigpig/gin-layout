package dashboard

import "syscall"

// rootDiskUsage 读取 macOS 根文件系统的共享容量，将同一 APFS 容器中的数据卷占用计入监控。
func rootDiskUsage() (DiskInfo, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs("/", &stat); err != nil {
		return DiskInfo{}, err
	}
	blockSize := uint64(stat.Bsize)
	disk := DiskInfo{
		Total: stat.Blocks * blockSize,
		Used:  (stat.Blocks - stat.Bfree) * blockSize,
		Free:  stat.Bavail * blockSize,
	}
	if capacity := disk.Used + disk.Free; capacity != 0 {
		disk.UsagePercent = float64(disk.Used) / float64(capacity) * 100
	}
	return disk, nil
}
