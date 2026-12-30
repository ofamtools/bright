package sysmon

import (
	"fmt"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/o-hostkit/sysstats"
)

// Meters turns a measurement into the three numbers of the page.
func Meters(s sysstats.Snapshot, warn, high int) []domain.SystemMeter {
	level := func(percent float64) string {
		switch {
		case percent >= float64(high):
			return "error"
		case percent >= float64(warn):
			return "warn"
		}
		return ""
	}
	return []domain.SystemMeter{
		{
			Part: domain.PartCPU, Name: "CPU", Percent: s.SysCPUPct, Known: s.HasCPU, Level: level(s.SysCPUPct),
			Note: fmt.Sprintf("%d cores, Mabuchii %s", s.CPUCores, domain.SystemPercent(s.AppCPUPct)),
		},
		{
			Part: domain.PartMemory, Name: "Memory", Percent: s.SysRAMPct, Known: s.HasRAM, Level: level(s.SysRAMPct),
			Note: fmt.Sprintf("%s of %s", domain.SystemSize(s.SysRAMBytes), domain.SystemSize(s.RAMTotalBytes)),
		},
		{
			Part: domain.PartDisk, Name: "Disk", Percent: s.DiskUsedPct, Known: s.HasDisk, Level: level(s.DiskUsedPct),
			Note: fmt.Sprintf("%s free of %s", domain.SystemSize(s.DiskFreeBytes), domain.SystemSize(s.DiskTotalBytes)),
		},
	}
}
