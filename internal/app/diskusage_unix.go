//go:build linux || darwin

package app

import (
	"fmt"
	"syscall"
)

// readDiskUsage measures the filesystem holding path, which must exist.
func readDiskUsage(path string) (DiskUsage, error) {
	var fs syscall.Statfs_t
	if err := syscall.Statfs(path, &fs); err != nil {
		return DiskUsage{}, fmt.Errorf("measuring %s: %w", path, err)
	}
	var file syscall.Stat_t
	if err := syscall.Stat(path, &file); err != nil {
		return DiskUsage{}, fmt.Errorf("measuring %s: %w", path, err)
	}
	block := uint64(fs.Bsize)
	return DiskUsage{
		Device: fmt.Sprint(file.Dev),
		Used:   int64((fs.Blocks - fs.Bfree) * block),
		Free:   int64(fs.Bavail * block),
	}, nil
}
