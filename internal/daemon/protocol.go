package daemon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/o-term/vt"
)

// DefaultSocketPath resolves the Unix domain socket path paired with dbPath.
// Honors MABUCHII_SOCKET / MAB_SOCKET if explicitly set.
func DefaultSocketPath(dbPath string) string {
	if env := domain.Env("SOCKET"); env != "" {
		return env
	}
	if dbPath == "" || dbPath == ":memory:" {
		home, _ := os.UserHomeDir()
		dbPath = domain.DefaultDBPath(home)
	}
	name := "mabuchii.sock"
	if filepath.Base(dbPath) == "bright.db" {
		name = "bright.sock"
	}
	return filepath.Join(filepath.Dir(dbPath), name)
}

// PIDPath returns the PID file path adjacent to sockPath.
func PIDPath(sockPath string) string {
	return strings.TrimSuffix(sockPath, ".sock") + ".pid"
}

// LogPath returns the daemon log path adjacent to sockPath.
func LogPath(sockPath string) string {
	return filepath.Join(filepath.Dir(sockPath), "daemon.log")
}

// Status is the immutable snapshot returned by `daemon.status`.
type Status struct {
	PID           int            `json:"pid"`
	Version       string         `json:"version"`
	Commit        string         `json:"commit"`
	Generation    int            `json:"generation,omitempty"`
	StartedAt     time.Time      `json:"startedAt"`
	UptimeSec     int64          `json:"uptimeSec"`
	SocketPath    string         `json:"socketPath"`
	DBPath        string         `json:"dbPath"`
	WebURL        string         `json:"webUrl,omitempty"`
	WebLANURL     string         `json:"webLanUrl,omitempty"`
	WebTLSEnabled bool           `json:"webTlsEnabled,omitempty"`
	WebShareURL   string         `json:"webShareUrl,omitempty"`
	PaneCount     int            `json:"paneCount"`
	Panes         []mux.PaneInfo `json:"panes,omitempty"`
	ActiveRuns    int            `json:"activeRuns"`     // that the engine is busy with
	LeftBehind    int            `json:"leftBehindRuns"` // that say so, but have no engine any more

	NotUpgraded  string `json:"notUpgraded,omitempty"`  // why the last upgrade did not happen
	DataNotReady string `json:"dataNotReady,omitempty"` // why the data are not open, or not of this version
	Waiting      bool   `json:"waiting,omitempty"`      // the data are not open, so only status and stop work

	ReleaseAtWork string `json:"releaseAtWork,omitempty"` // the names of the runs that make a release now
	Later         string `json:"later,omitempty"`         // that the daemon follows after the release, when somebody asked for it
}

// UpgradeResponse is returned by `daemon.upgrade` immediately before the daemon
// replaces itself in place via syscall.Exec while keeping all live PTYs open.
type UpgradeResponse struct {
	PID            int    `json:"pid"`
	Generation     int    `json:"generation"`
	PaneCount      int    `json:"paneCount"`
	ExePath        string `json:"exePath"`
	Later          string `json:"later,omitempty"` // why nothing is replaced yet, and when it will be
	AlreadyCurrent bool   `json:"alreadyCurrent,omitempty"`
}

type rpcReq struct {
	ID     uint64          `json:"id,omitempty"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

type rpcResp struct {
	ID    uint64          `json:"id,omitempty"`
	Data  json.RawMessage `json:"data,omitempty"`
	Error string          `json:"error,omitempty"`
}

type pushEvent struct {
	Event     string            `json:"event"` // "dirty", "store", "panes", "subagents", "app_subscribed", "app_keys", "app_page", "notice"
	PaneID    string            `json:"paneId,omitempty"`
	Panes     []mux.PaneInfo    `json:"panes,omitempty"`
	Subagents []domain.Subagent `json:"subagents,omitempty"`
	// SubagentsJoined says that Subagents is the whole list, child panes too.
	SubagentsJoined bool         `json:"subagentsJoined,omitempty"`
	Keys            []keymap.Key `json:"keys,omitempty"`
	Text            string       `json:"text,omitempty"`
}

type snapshotWire struct {
	Cols          int       `json:"cols"`
	Rows          int       `json:"rows"`
	CursorX       int       `json:"cursorX"`
	CursorY       int       `json:"cursorY"`
	CursorVisible bool      `json:"cursorVisible"`
	Title         string    `json:"title,omitempty"`
	Epoch         uint64    `json:"epoch"`
	Scrollback    int       `json:"scrollback,omitempty"`
	ScrollOffset  int       `json:"scrollOffset,omitempty"`
	CellsB64      string    `json:"cellsB64"`
	Links         []vt.Link `json:"links,omitempty"`
	CellLinksB64  string    `json:"cellLinksB64,omitempty"`
}

// EncodeCells packs a slice of vt.Cell into a compact binary base64 string (14 bytes/cell).
func EncodeCells(cells []vt.Cell) string { return vt.EncodeCells(cells) }

// DecodeCells unpacks a base64 binary cell slice into dst (reusing capacity when possible).
func DecodeCells(b64 string, dst []vt.Cell) ([]vt.Cell, error) { return vt.DecodeCells(b64, dst) }

func encodeCellLinks(cells []vt.Cell) string { return vt.EncodeCellLinks(cells) }
