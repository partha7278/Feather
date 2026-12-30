//go:build !linux && !darwin

package app

import (
	"errors"
	"fmt"
)

func readDiskUsage(path string) (DiskUsage, error) {
	return DiskUsage{}, fmt.Errorf("measuring %s: %w", path, errors.ErrUnsupported)
}
