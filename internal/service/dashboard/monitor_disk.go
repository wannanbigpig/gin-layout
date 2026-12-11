//go:build !darwin

package dashboard

import "github.com/shirou/gopsutil/v4/disk"

// rootDiskUsage 读取根文件系统的总容量、已用容量及使用率。
func rootDiskUsage() (DiskInfo, error) {
	usage, err := disk.Usage("/")
	if err != nil {
		return DiskInfo{}, err
	}
	return DiskInfo{
		Total:        usage.Total,
		Used:         usage.Used,
		Free:         usage.Free,
		UsagePercent: usage.UsedPercent,
	}, nil
}
