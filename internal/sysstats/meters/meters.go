// Package meters words what sysstats measured for the bottom bar: which meters there are, what
// each says, how many fit, and from where on a value is a warning. It draws nothing.
package meters

import (
	"fmt"
	"math"

	"bright/internal/sysstats"

	"github.com/mattn/go-runewidth"
)

const (
	DefaultWarnPct  = 80
	DefaultErrorPct = 92

	Separator = " · "
	End       = " │ "
)

// Meter is one formatted bottom-bar telemetry chunk (CPU, RAM, or Disk).
type Meter struct {
	label       string
	value       string
	severityPct float64
	part        int // which part of the System page shows more
}

// Label is the name before the value.
func (m Meter) Label() string { return m.label }

// Value is what was measured, in words.
func (m Meter) Value() string { return m.value }

// Severity is the percentage that decides on the color.
func (m Meter) Severity() float64 { return m.severityPct }

// Part is the part of the System page that shows more.
func (m Meter) Part() int { return m.part }

func round(v float64) int {
	return int(math.Round(sysstats.ClampPct(v)))
}

// Of is the meters for what was measured, the most important first.
func Of(snap sysstats.Snapshot, diskFree bool) []Meter {
	segs := make([]Meter, 0, 3)
	if snap.HasCPU {
		val := fmt.Sprintf("%d%%/%d%%", round(snap.AppCPUPct), round(snap.SysCPUPct))
		if snap.CPUCores > 0 {
			val += fmt.Sprintf(" %dc", snap.CPUCores)
		}
		segs = append(segs, Meter{
			label:       "CPU ",
			value:       val,
			severityPct: max(snap.AppCPUPct, snap.SysCPUPct),
		})
	}
	if snap.HasRAM {
		val := fmt.Sprintf("%d%%/%d%%", round(snap.AppRAMPct), round(snap.SysRAMPct))
		if snap.RAMTotalBytes > 0 {
			val += " " + sysstats.FormatBytesCompact(snap.RAMTotalBytes)
		}
		segs = append(segs, Meter{
			label:       "RAM ",
			value:       val,
			severityPct: max(snap.AppRAMPct, snap.SysRAMPct),
			part:        1,
		})
	}
	if snap.HasDisk {
		var val string
		if diskFree {
			val = sysstats.FormatBytesCompact(snap.DiskFreeBytes) + " free"
		} else {
			val = fmt.Sprintf("%d%%", round(snap.DiskUsedPct))
			if snap.DiskTotalBytes > 0 {
				val += "/" + sysstats.FormatBytesCompact(snap.DiskTotalBytes)
			}
		}
		segs = append(segs, Meter{
			label:       "DSK ",
			value:       val,
			severityPct: snap.DiskUsedPct,
			part:        2,
		})
	}
	return segs
}

// Fit drops trailing segments (Disk first, then RAM, then CPU)
// until the rendered segments plus trailing divider fit strictly within maxW.
func Fit(segs []Meter, maxW int) []Meter {
	if len(segs) == 0 || maxW <= 0 {
		return nil
	}
	sepW := runewidth.StringWidth(Separator)
	endW := runewidth.StringWidth(End)
	for n := len(segs); n >= 1; n-- {
		totalW := endW
		for i := 0; i < n; i++ {
			if i > 0 {
				totalW += sepW
			}
			totalW += runewidth.StringWidth(segs[i].Label()) + runewidth.StringWidth(segs[i].Value())
		}
		if totalW <= maxW {
			return segs[:n]
		}
	}
	return nil
}

// Thresholds are the percentages for a warning and an error, set right when they make no sense.
func Thresholds(warnPct, errPct int) (int, int) {
	if warnPct <= 0 || warnPct > 100 {
		warnPct = DefaultWarnPct
	}
	if errPct <= 0 || errPct > 100 {
		errPct = DefaultErrorPct
	}
	if errPct < warnPct {
		errPct = warnPct
	}
	return warnPct, errPct
}
