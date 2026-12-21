package mux

import "bright/internal/vt"

// Backend abstracts the live PTY multiplexer so the TUI, CLI, MCP, and Pipeline Engine
// work identically against either an in-process *Multiplexer (--demo/tests) or a
// detached bright daemon client that survives TUI restarts.
type Backend interface {
	SetDirtyCallback(fn func(paneID string))
	SetStateChangeCallback(fn StateChangeFunc)
	Spawn(opts SpawnOptions) (PaneInfo, error)
	Write(paneID string, data []byte) error
	SendLine(paneID, text string, submit bool) error
	Resize(paneID string, cols, rows int) error
	Stop(paneID string) error
	Close(paneID string) error
	StopAll()
	Detach() error
	IsRemote() bool
	List() []PaneInfo
	Get(paneID string) (PaneInfo, bool)
	SnapshotCells(paneID string, dst []vt.Cell) (vt.Snapshot, error)
	SnapshotText(paneID string) (string, error)
	RecentLines(paneID string, n int) ([]string, error)
}
