// Package mux adapts ofam.dev/o-term/mux with Mabuchii pane environment variables
// and domain.Record harness construction.
package mux

import (
	"os"
	"path/filepath"
	"strings"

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

// SetHostEnv configures m so every spawned pane receives the host daemon's
// MABUCHII_DB / MAB_DB, MABUCHII_SOCKET / MAB_SOCKET, and hook socket env vars
// unless explicitly overridden in opts.Env.
func SetHostEnv(m *Multiplexer, dbPath, sockPath string) {
	if m == nil {
		return
	}
	m.SetSpawnEnv(mabuchiiSpawnEnvForHost(normalizeHostDBPath(dbPath), normalizeHostSockPath(sockPath)))
}

func mabuchiiSpawnEnv(opts SpawnOptions, baseEnv []string) []string {
	return mabuchiiSpawnEnvForHost("", "")(opts, baseEnv)
}

func mabuchiiSpawnEnvForHost(dbPath, sockPath string) func(SpawnOptions, []string) []string {
	return func(opts SpawnOptions, baseEnv []string) []string {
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
		extra = appendHostPair(extra, "DB", dbPath, opts.Env, baseEnv)
		extra = appendHostPair(extra, "SOCKET", sockPath, opts.Env, baseEnv)
		if sockVal, ok := lookupDualEnv(opts.Env, "SOCKET"); ok {
			if _, hookOverride := lookupDualEnv(opts.Env, "HOOK_SOCKET"); !hookOverride {
				if hasEnvKey(baseEnv, "MAB_HOOK_SOCKET") {
					extra = append(extra, "MAB_HOOK_SOCKET="+sockVal)
				}
				if hasEnvKey(baseEnv, "MABUCHII_HOOK_SOCKET") {
					extra = append(extra, "MABUCHII_HOOK_SOCKET="+sockVal)
				}
			}
		} else {
			extra = appendHostPair(extra, "HOOK_SOCKET", sockPath, opts.Env, baseEnv)
		}
		if exe, err := os.Executable(); err == nil && exe != "" {
			extra = append(extra, "MAB_BIN="+exe, "MABUCHII_BIN="+exe)
		}
		return extra
	}
}

func appendHostPair(dst []string, suffix, hostVal string, overrideEnv, baseEnv []string) []string {
	mabKey, fullKey := "MAB_"+suffix, "MABUCHII_"+suffix
	mabVal, hasMab := lookupEnvKey(overrideEnv, mabKey)
	fullVal, hasFull := lookupEnvKey(overrideEnv, fullKey)
	switch {
	case hasMab && hasFull:
		return dst
	case hasFull:
		if hasEnvKey(baseEnv, mabKey) {
			return append(dst, mabKey+"="+fullVal)
		}
		return dst
	case hasMab:
		if hasEnvKey(baseEnv, fullKey) {
			return append(dst, fullKey+"="+mabVal)
		}
		return dst
	case hostVal != "":
		return append(dst, domain.DualEnv(suffix, hostVal)...)
	default:
		return dst
	}
}

func normalizeHostDBPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || p == ":memory:" || strings.HasPrefix(p, "file:") {
		return ""
	}
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return p
}

func normalizeHostSockPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return p
}

func lookupDualEnv(env []string, suffix string) (string, bool) {
	if v, ok := lookupEnvKey(env, "MABUCHII_"+suffix); ok {
		return v, true
	}
	return lookupEnvKey(env, "MAB_"+suffix)
}

func lookupEnvKey(env []string, key string) (string, bool) {
	val, found := "", false
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && k == key {
			val, found = v, true
		}
	}
	return val, found
}

func hasEnvKey(env []string, key string) bool {
	_, ok := lookupEnvKey(env, key)
	return ok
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
