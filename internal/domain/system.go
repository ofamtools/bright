package domain

import "ofam.dev/o-hostkit/sysmon"

// Settings of the System page and its actions.
const (
	SystemPageSetting     = "ui.system_page"
	SystemSecondsSetting  = "system.measure_seconds"
	SystemQuietSetting    = "system.quiet_minutes"
	SystemLeftoverSetting = "system.leftover_minutes"
	SystemWaitSetting     = "system.stop_wait_seconds"
	SystemKeepSetting     = "system.keep_paths"
	SystemOwnSetting      = "system.system_paths"
	SystemTempSetting     = "system.leftover_paths"
	SystemWaitsSetting    = "system.waiting_programs"
)

// SystemSourceKind is the noun of a tool that adds rows.
const SystemSourceKind = "system_source"

// The three parts of the computer that the System page shows.
const (
	PartCPU    = sysmon.PartCPU
	PartMemory = sysmon.PartMemory
	PartDisk   = sysmon.PartDisk
)

// How safe it is to stop a program or to free a place on the disk.
const (
	SystemSafe    = sysmon.SafetySafe
	SystemCareful = sysmon.SafetyCareful
	SystemKeep    = sysmon.SafetyKeep
)

// What can be done with a row. Kill is only offered after Stop did not work.
const (
	SystemStop   = sysmon.VerbStop
	SystemKill   = sysmon.VerbKill
	SystemFree   = sysmon.VerbFree
	SystemTrim   = sysmon.VerbTrim
	SystemAllow  = sysmon.VerbAllow
	SystemRevoke = sysmon.VerbRevoke
)

// SystemMabuchii is the source of the rows that Mabuchii knows by itself.
const SystemMabuchii = sysmon.OwnSource

// SystemToolRow starts the ID of the row about a source itself.
const SystemToolRow = sysmon.ToolRowPrefix

type (
	SystemRow    = sysmon.Row
	SystemMeter  = sysmon.Meter
	SystemView   = sysmon.View
	SystemAsk    = sysmon.Ask
	SystemPlan   = sysmon.Plan
	SystemDone   = sysmon.Done
	SystemSource = sysmon.Source
	SystemList   = sysmon.List
)

// FindSystemRow looks for a row and in the rows below it.
func FindSystemRow(rows []SystemRow, match func(SystemRow) bool) (SystemRow, bool) {
	return sysmon.FindRow(rows, match)
}

// SortSystemRows puts the biggest user of a part first, at every depth. It returns new slices.
func SortSystemRows(rows []SystemRow, part string) []SystemRow {
	return sysmon.SortRows(rows, part)
}

// ParseSystemSource reads a system_source record.
func ParseSystemSource(rec Record) SystemSource {
	return sysmon.ParseSource(rec.ID, rec.Title(), rec.BoolProp("enabled") && !rec.BoolProp("archived"), rec.Props)
}

// SystemSize is a number of bytes in three or four signs: 512M, 36G, 1.5T.
func SystemSize(b uint64) string { return sysmon.FormatSize(b) }

// SystemPercent is a share, with one digit after the point where that says something.
func SystemPercent(v float64) string { return sysmon.FormatPercent(v) }
