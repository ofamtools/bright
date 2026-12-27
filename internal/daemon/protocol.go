package daemon

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"bright/internal/keymap"
	"bright/internal/mux"
	"bright/internal/vt"
)

// DefaultSocketPath resolves the Unix domain socket path paired with dbPath.
// Honors BRIGHT_SOCKET if explicitly set.
func DefaultSocketPath(dbPath string) string {
	if env := strings.TrimSpace(os.Getenv("BRIGHT_SOCKET")); env != "" {
		return env
	}
	if dbPath != "" && dbPath != ":memory:" {
		return filepath.Join(filepath.Dir(dbPath), "bright.sock")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "share", "bright", "bright.sock")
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
	PID        int            `json:"pid"`
	Version    string         `json:"version"`
	Commit     string         `json:"commit"`
	Generation int            `json:"generation,omitempty"`
	StartedAt  time.Time      `json:"startedAt"`
	UptimeSec  int64          `json:"uptimeSec"`
	SocketPath string         `json:"socketPath"`
	DBPath     string         `json:"dbPath"`
	WebURL     string         `json:"webUrl,omitempty"`
	PaneCount  int            `json:"paneCount"`
	Panes      []mux.PaneInfo `json:"panes,omitempty"`
	ActiveRuns int            `json:"activeRuns"`     // that the engine is busy with
	LeftBehind int            `json:"leftBehindRuns"` // that say so, but have no engine any more

	NotUpgraded  string `json:"notUpgraded,omitempty"`  // why the last upgrade did not happen
	DataNotReady string `json:"dataNotReady,omitempty"` // why the data are not open, or not of this version
	Waiting      bool   `json:"waiting,omitempty"`      // the data are not open, so only status and stop work

	ReleaseAtWork string `json:"releaseAtWork,omitempty"` // the names of the runs that make a release now
	Later         string `json:"later,omitempty"`         // that the daemon follows after the release, when somebody asked for it
}

// UpgradeResponse is returned by `daemon.upgrade` immediately before the daemon
// replaces itself in place via syscall.Exec while keeping all live PTYs open.
type UpgradeResponse struct {
	PID        int    `json:"pid"`
	Generation int    `json:"generation"`
	PaneCount  int    `json:"paneCount"`
	ExePath    string `json:"exePath"`
	Later      string `json:"later,omitempty"` // why nothing is replaced yet, and when it will be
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
	Event  string         `json:"event"` // "dirty", "store", "panes", "app_subscribed", "app_keys", "app_page", "notice"
	PaneID string         `json:"paneId,omitempty"`
	Panes  []mux.PaneInfo `json:"panes,omitempty"`
	Keys   []keymap.Key   `json:"keys,omitempty"`
	Text   string         `json:"text,omitempty"`
}

type snapshotWire struct {
	Cols          int    `json:"cols"`
	Rows          int    `json:"rows"`
	CursorX       int    `json:"cursorX"`
	CursorY       int    `json:"cursorY"`
	CursorVisible bool   `json:"cursorVisible"`
	Title         string `json:"title,omitempty"`
	Epoch         uint64 `json:"epoch"`
	Scrollback    int    `json:"scrollback,omitempty"`
	ScrollOffset  int    `json:"scrollOffset,omitempty"`
	CellsB64      string `json:"cellsB64"`
}

const wireCellBytes = 14

// EncodeCells packs a slice of vt.Cell into a compact binary base64 string (14 bytes/cell).
func EncodeCells(cells []vt.Cell) string {
	if len(cells) == 0 {
		return ""
	}
	buf := make([]byte, len(cells)*wireCellBytes)
	for i, c := range cells {
		off := i * wireCellBytes
		binary.LittleEndian.PutUint32(buf[off:], uint32(c.Rune))
		binary.LittleEndian.PutUint32(buf[off+4:], uint32(c.FG))
		binary.LittleEndian.PutUint32(buf[off+8:], uint32(c.BG))
		buf[off+12] = byte(c.Attrs)
		buf[off+13] = c.Width
	}
	return base64.StdEncoding.EncodeToString(buf)
}

// DecodeCells unpacks a base64 binary cell slice into dst (reusing capacity when possible).
func DecodeCells(b64 string, dst []vt.Cell) ([]vt.Cell, error) {
	if b64 == "" {
		return dst[:0], nil
	}
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil, err
	}
	n := len(raw) / wireCellBytes
	if cap(dst) < n {
		dst = make([]vt.Cell, n)
	} else {
		dst = dst[:n]
	}
	for i := 0; i < n; i++ {
		off := i * wireCellBytes
		dst[i] = vt.Cell{
			Rune:  rune(binary.LittleEndian.Uint32(raw[off:])),
			FG:    vt.Color(binary.LittleEndian.Uint32(raw[off+4:])),
			BG:    vt.Color(binary.LittleEndian.Uint32(raw[off+8:])),
			Attrs: vt.Attr(raw[off+12]),
			Width: raw[off+13],
		}
	}
	return dst, nil
}
