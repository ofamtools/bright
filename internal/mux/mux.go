// Package mux adapts ofam.dev/o-term/mux with Mabuchii pane environment variables
// and domain.Record harness construction.
package mux

import (
	"os"

	"ofam.dev/mabuchii/internal/domain"
	omux "ofam.dev/o-term/mux"
)

const (
	BoxEmpty      = omux.BoxEmpty
	BoxTyped      = omux.BoxTyped
	BoxUnsure     = omux.BoxUnsure
	ShellPrompt   = omux.ShellPrompt
	ShellProgram  = omux.ShellProgram
	ModelArgsProp = omux.ModelArgsProp
)

var ErrPlainKeysOnly = omux.ErrPlainKeysOnly

type (
	Backend           = omux.Backend
	BeforeStart       = omux.BeforeStart
	BoxState          = omux.BoxState
	DecodedKey        = omux.DecodedKey
	HandoffPane       = omux.HandoffPane
	HarnessSpec       = omux.HarnessSpec
	KeyDecoder        = omux.KeyDecoder
	KeyProtocol       = omux.KeyProtocol
	KeyWriter         = omux.KeyWriter
	Multiplexer       = omux.Multiplexer
	PaneHistory       = omux.PaneHistory
	PaneIDSource      = omux.PaneIDSource
	PaneInfo          = omux.PaneInfo
	Program           = omux.Program
	ProgramStart      = omux.ProgramStart
	ShellState        = omux.ShellState
	SpawnOptions      = omux.SpawnOptions
	StartRules        = omux.StartRules
	StateChangeFunc   = omux.StateChangeFunc
	StyledPaneHistory = omux.StyledPaneHistory
)

// New creates a new Multiplexer pre-wired with Mabuchii's pane environment variables.
func New(onDirty func(paneID string)) *Multiplexer {
	m := omux.New(onDirty)
	m.SetSpawnEnv(mabuchiiSpawnEnv)
	return m
}

func mabuchiiSpawnEnv(opts SpawnOptions, _ []string) []string {
	extra := []string{
		"MAB_PANE_ID=" + opts.ID,
		"MAB_TASK_ID=" + opts.TaskID,
		"MAB_LANE_ID=" + opts.LaneID,
		"MAB_PROJECT_ID=" + opts.ProjectID,
		"MABUCHII_PANE_ID=" + opts.ID,
		"MABUCHII_TASK_ID=" + opts.TaskID,
		"MABUCHII_LANE_ID=" + opts.LaneID,
		"MABUCHII_PROJECT_ID=" + opts.ProjectID,
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		extra = append(extra, "MAB_BIN="+exe, "MABUCHII_BIN="+exe)
	}
	return extra
}

// HarnessFromRecord builds a HarnessSpec from a store `harness` record.
func HarnessFromRecord(rec domain.Record) HarnessSpec {
	return omux.HarnessFromProps(rec.ID, rec.StringProp)
}

func BuiltinHarness(id string) HarnessSpec { return omux.BuiltinHarness(id) }
func SupportedHarnesses() []HarnessSpec    { return omux.SupportedHarnesses() }
func ClearCloseOnExec(fd uintptr) error    { return omux.ClearCloseOnExec(fd) }
func DecodeKeys(buf []byte) []DecodedKey   { return omux.DecodeKeys(buf) }
func SendKeys(b Backend, paneID string, raw []byte) error {
	return omux.SendKeys(b, paneID, raw)
}
func SendPlainKeys(b Backend, paneID string, raw []byte) error {
	return omux.SendPlainKeys(b, paneID, raw)
}
func SnapshotCopyHistory(b Backend, paneID string) (StyledPaneHistory, bool) {
	return omux.SnapshotCopyHistory(b, paneID)
}
