//go:build !darwin && !linux

package sysstats

import (
	"context"
	"errors"
)

var errUnsupported = errors.New("sysstats: unsupported platform")

func readCPUTicks() (CPUTicks, error) {
	return CPUTicks{}, errUnsupported
}

func readMemory() (used, total uint64, err error) {
	return 0, 0, errUnsupported
}

func volumeBytes(string) (free, total uint64, err error) {
	return 0, 0, errUnsupported
}

func readAppTreeUsage(context.Context, int, int) (ProcessTreeStats, bool) {
	return ProcessTreeStats{}, false
}
