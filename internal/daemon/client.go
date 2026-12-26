package daemon

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/mux"
	"bright/internal/pipeline"
	"bright/internal/signals"
	"bright/internal/vt"
)

// Client connects to a detached bright daemon over a Unix domain socket.
// It implements BOTH mux.Backend and pipeline.Runner with zero-lag push-cached
// pane lists and epoch-keyed VT100 snapshot caching.
// Strictly encapsulated: zero exported fields.
type Client struct {
	sockPath string

	reqMu   sync.Mutex
	reqConn net.Conn
	reqRdr  *bufio.Reader
	reqEnc  *json.Encoder
	nextID  atomic.Uint64

	subMu   sync.Mutex
	subConn net.Conn

	appSubMu      sync.Mutex
	appSubConn    net.Conn
	appSubStarted bool
	onAppKeys     func(keys []keymap.Key)

	cacheMu sync.RWMutex
	panes   []mux.PaneInfo
	snaps   map[string]vt.Snapshot
	onDirty func(paneID string)
	notices func(text string)
	closed  atomic.Bool
}

// Dial connects to an already-running bright daemon on sockPath.
func Dial(sockPath string) (*Client, error) {
	conn, err := net.DialTimeout("unix", sockPath, 800*time.Millisecond)
	if err != nil {
		return nil, err
	}
	c := &Client{
		sockPath: sockPath,
		reqConn:  conn,
		reqRdr:   bufio.NewReaderSize(conn, 64*1024),
		reqEnc:   json.NewEncoder(conn),
		snaps:    make(map[string]vt.Snapshot),
	}
	// Prime local pane list immediately so first TUI frame is 0-RTT.
	if list, err := c.fetchList(); err == nil {
		c.cacheMu.Lock()
		c.panes = list
		c.cacheMu.Unlock()
	}
	c.startSubscriber()
	return c, nil
}

// EnsureRunning connects to the daemon for (dbPath, sockPath), automatically launching
// a detached background `bright daemon serve` process if none is listening yet.
func EnsureRunning(dbPath, sockPath string) (*Client, error) {
	if c, err := Dial(sockPath); err == nil {
		return c, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("resolve executable: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(sockPath), 0o755); err != nil {
		return nil, err
	}
	logFile, err := os.OpenFile(LogPath(sockPath), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, "daemon", "serve", "--db", dbPath, "--socket", sockPath)
	cmd.Stdin = nil
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		return nil, fmt.Errorf("spawn bright daemon: %w", err)
	}
	_ = cmd.Process.Release()
	_ = logFile.Close()

	deadline := time.Now().Add(3 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		c, derr := Dial(sockPath)
		if derr == nil {
			return c, nil
		}
		lastErr = derr
		time.Sleep(35 * time.Millisecond)
	}
	return nil, fmt.Errorf("bright daemon did not start within 3s: %w", lastErr)
}

func (c *Client) startSubscriber() {
	go func() {
		backoff := 40 * time.Millisecond
		for !c.closed.Load() {
			sub, err := net.DialTimeout("unix", c.sockPath, 800*time.Millisecond)
			if err != nil {
				if c.closed.Load() {
					return
				}
				time.Sleep(backoff)
				if backoff < 300*time.Millisecond {
					backoff += 40 * time.Millisecond
				}
				continue
			}
			backoff = 40 * time.Millisecond
			enc := json.NewEncoder(sub)
			if err := enc.Encode(rpcReq{Method: "subscribe"}); err != nil {
				_ = sub.Close()
				continue
			}
			c.subMu.Lock()
			if c.closed.Load() {
				c.subMu.Unlock()
				_ = sub.Close()
				return
			}
			c.subConn = sub
			c.subMu.Unlock()

			rdr := bufio.NewReaderSize(sub, 64*1024)
			for {
				line, err := rdr.ReadBytes('\n')
				if err != nil {
					break
				}
				var ev pushEvent
				if err := json.Unmarshal(line, &ev); err != nil {
					continue
				}
				c.cacheMu.Lock()
				if ev.Panes != nil {
					c.panes = ev.Panes
				}
				cb, notice := c.onDirty, c.notices
				c.cacheMu.Unlock()

				if ev.Event == "notice" {
					if notice != nil {
						notice(ev.Text)
					}
					continue
				}

				if cb != nil {
					if ev.Event == "store" {
						cb("__store__")
					} else {
						cb(ev.PaneID)
					}
				}
			}
			_ = sub.Close()
			if c.closed.Load() {
				return
			}
			time.Sleep(backoff)
		}
	}()
}

func (c *Client) reconnectReqLocked() error {
	if c.reqConn != nil {
		_ = c.reqConn.Close()
		c.reqConn = nil
	}
	deadline := time.Now().Add(1500 * time.Millisecond)
	backoff := 25 * time.Millisecond
	var lastErr error
	for time.Now().Before(deadline) {
		if c.closed.Load() {
			return errors.New("daemon client detached")
		}
		conn, err := net.DialTimeout("unix", c.sockPath, 500*time.Millisecond)
		if err == nil {
			c.reqConn = conn
			c.reqRdr = bufio.NewReaderSize(conn, 64*1024)
			c.reqEnc = json.NewEncoder(conn)
			return nil
		}
		lastErr = err
		time.Sleep(backoff)
		if backoff < 100*time.Millisecond {
			backoff += 25 * time.Millisecond
		}
	}
	if lastErr != nil {
		return lastErr
	}
	return errors.New("daemon connection closed")
}

func (c *Client) call(method string, params any, out any) error {
	if c.closed.Load() {
		return errors.New("daemon client detached")
	}
	var rawParams json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return err
		}
		rawParams = b
	}
	id := c.nextID.Add(1)

	c.reqMu.Lock()
	defer c.reqMu.Unlock()

	canRetry := method != "daemon.stop" && method != "daemon.upgrade"
	for attempt := 0; attempt < 2; attempt++ {
		if c.reqConn == nil {
			if !canRetry || attempt > 0 {
				return errors.New("daemon connection closed")
			}
			if err := c.reconnectReqLocked(); err != nil {
				return err
			}
		}
		if err := c.reqEnc.Encode(rpcReq{ID: id, Method: method, Params: rawParams}); err != nil {
			if canRetry && attempt == 0 && !c.closed.Load() {
				if rerr := c.reconnectReqLocked(); rerr == nil {
					continue
				}
			}
			return err
		}
		line, err := c.reqRdr.ReadBytes('\n')
		if err != nil {
			if canRetry && attempt == 0 && !c.closed.Load() {
				if rerr := c.reconnectReqLocked(); rerr == nil {
					continue
				}
			}
			return err
		}
		var resp rpcResp
		if err := json.Unmarshal(line, &resp); err != nil {
			return err
		}
		if resp.Error != "" {
			return errors.New(resp.Error)
		}
		if out != nil && len(resp.Data) > 0 {
			return json.Unmarshal(resp.Data, out)
		}
		return nil
	}
	return errors.New("daemon call failed")
}

// Status queries daemon runtime status, PID, pane count, and active runs.
func (c *Client) Status() (Status, error) {
	var st Status
	err := c.call("daemon.status", nil, &st)
	return st, err
}

// DaemonPID is the process that runs the panes, or 0 when it does not answer.
func (c *Client) DaemonPID() int {
	st, err := c.Status()
	if err != nil {
		return 0
	}
	return st.PID
}

// WebURL returns the daemon's active local Web UI URL, if running.
func (c *Client) WebURL() string {
	st, err := c.Status()
	if err != nil {
		return ""
	}
	return st.WebURL
}

// UpgradeDaemon requests an in-place zero-loss exec upgrade of the running
// daemon to exePath while keeping all live PTY panes and child processes alive.
func (c *Client) UpgradeDaemon(exePath string) (UpgradeResponse, error) {
	var resp UpgradeResponse
	err := c.call("daemon.upgrade", map[string]string{"exePath": exePath}, &resp)
	return resp, err
}

// StopDaemon requests the detached daemon process to shut down gracefully.
func (c *Client) StopDaemon() error {
	return c.call("daemon.stop", nil, nil)
}

// SendAppKeys relays keystrokes through the daemon to every connected live TUI client.
func (c *Client) SendAppKeys(keys []keymap.Key) (int, error) {
	var res struct {
		Delivered int `json:"delivered"`
	}
	if err := c.call("app.send", map[string]any{"keys": keys}, &res); err != nil {
		return 0, err
	}
	return res.Delivered, nil
}

// ReportHook delivers a structured agent hook event directly to the daemon for
// high-signal turn/pane capture and artifact extraction.
func (c *Client) ReportHook(ev signals.HookEvent) (signals.HookIngestResult, error) {
	var res signals.HookIngestResult
	err := c.call("agent.hook", ev, &res)
	return res, err
}

// ReportHookRaw delivers a raw JSON hook payload (e.g. Claude Code or Codex hook stdin)
// to the daemon, which normalizes and ingests it via signals.ParseHookPayload.
func (c *Client) ReportHookRaw(raw json.RawMessage) (signals.HookIngestResult, error) {
	var res signals.HookIngestResult
	err := c.call("agent.hook", raw, &res)
	return res, err
}

// SendNotice shows one line in the status row of every open window.
func (c *Client) SendNotice(text string) error {
	return c.call("app.notice", map[string]string{"text": text}, nil)
}

// SetNoticeCallback is for what others tell the owner with SendNotice.
func (c *Client) SetNoticeCallback(fn func(text string)) {
	c.cacheMu.Lock()
	c.notices = fn
	c.cacheMu.Unlock()
}

// SetAppKeyCallback registers this client as a live interactive TUI receiver for `app.send`.
func (c *Client) SetAppKeyCallback(fn func(keys []keymap.Key)) {
	c.appSubMu.Lock()
	c.onAppKeys = fn
	start := fn != nil && !c.appSubStarted && !c.closed.Load()
	if start {
		c.appSubStarted = true
	}
	c.appSubMu.Unlock()
	if !start {
		return
	}
	conn, rdr := c.dialAppKeySub()
	go c.runAppKeySubscriber(conn, rdr)
}

func (c *Client) dialAppKeySub() (net.Conn, *bufio.Reader) {
	if c.closed.Load() {
		return nil, nil
	}
	conn, err := net.DialTimeout("unix", c.sockPath, 800*time.Millisecond)
	if err != nil {
		return nil, nil
	}
	enc := json.NewEncoder(conn)
	if err := enc.Encode(rpcReq{Method: "subscribe_app"}); err != nil {
		_ = conn.Close()
		return nil, nil
	}
	rdr := bufio.NewReaderSize(conn, 64*1024)
	_ = conn.SetReadDeadline(time.Now().Add(800 * time.Millisecond))
	line, err := rdr.ReadBytes('\n')
	_ = conn.SetReadDeadline(time.Time{})
	if err != nil {
		_ = conn.Close()
		return nil, nil
	}
	var ack pushEvent
	if err := json.Unmarshal(line, &ack); err != nil || ack.Event != "app_subscribed" {
		_ = conn.Close()
		return nil, nil
	}
	c.appSubMu.Lock()
	if c.closed.Load() {
		c.appSubMu.Unlock()
		_ = conn.Close()
		return nil, nil
	}
	c.appSubConn = conn
	c.appSubMu.Unlock()
	return conn, rdr
}

func (c *Client) runAppKeySubscriber(conn net.Conn, rdr *bufio.Reader) {
	backoff := 40 * time.Millisecond
	for !c.closed.Load() {
		if conn == nil {
			conn, rdr = c.dialAppKeySub()
			if conn == nil {
				if c.closed.Load() {
					return
				}
				time.Sleep(backoff)
				if backoff < 300*time.Millisecond {
					backoff += 40 * time.Millisecond
				}
				continue
			}
			backoff = 40 * time.Millisecond
		}
		for {
			line, err := rdr.ReadBytes('\n')
			if err != nil {
				break
			}
			var ev pushEvent
			if err := json.Unmarshal(line, &ev); err != nil {
				continue
			}
			if ev.Event != "app_keys" || len(ev.Keys) == 0 {
				continue
			}
			c.appSubMu.Lock()
			cb := c.onAppKeys
			c.appSubMu.Unlock()
			if cb != nil {
				cb(ev.Keys)
			}
		}
		_ = conn.Close()
		conn, rdr = nil, nil
		if c.closed.Load() {
			return
		}
		time.Sleep(backoff)
	}
}

// --- mux.Backend implementation ---

func (c *Client) IsRemote() bool { return true }

// Detach closes the client's Unix socket connections without stopping ANY daemon panes or runs.
func (c *Client) Detach() error {
	c.closed.Store(true)
	c.reqMu.Lock()
	if c.reqConn != nil {
		_ = c.reqConn.Close()
		c.reqConn = nil
	}
	c.reqMu.Unlock()

	c.subMu.Lock()
	if c.subConn != nil {
		_ = c.subConn.Close()
		c.subConn = nil
	}
	c.subMu.Unlock()

	c.appSubMu.Lock()
	if c.appSubConn != nil {
		_ = c.appSubConn.Close()
		c.appSubConn = nil
	}
	c.appSubMu.Unlock()
	return nil
}

// StopAll detaches the client cleanly so quitting the TUI NEVER kills daemon-owned PTYs.
func (c *Client) StopAll() {
	_ = c.Detach()
}

func (c *Client) SetDirtyCallback(fn func(paneID string)) {
	c.cacheMu.Lock()
	c.onDirty = fn
	c.cacheMu.Unlock()
}

func (c *Client) SetStateChangeCallback(_ mux.StateChangeFunc) {
	// State change persistence and signal extraction run inside the daemon itself.
}

func (c *Client) fetchList() ([]mux.PaneInfo, error) {
	var list []mux.PaneInfo
	if err := c.call("mux.list", nil, &list); err != nil {
		return nil, err
	}
	return list, nil
}

func (c *Client) List() []mux.PaneInfo {
	c.cacheMu.RLock()
	out := append([]mux.PaneInfo(nil), c.panes...)
	c.cacheMu.RUnlock()
	return out
}

func (c *Client) Get(paneID string) (mux.PaneInfo, bool) {
	c.cacheMu.RLock()
	for _, p := range c.panes {
		if p.ID == paneID {
			c.cacheMu.RUnlock()
			return p, true
		}
	}
	c.cacheMu.RUnlock()
	var res struct {
		Found bool         `json:"found"`
		Pane  mux.PaneInfo `json:"pane"`
	}
	if err := c.call("mux.get", map[string]string{"id": paneID}, &res); err == nil && res.Found {
		return res.Pane, true
	}
	return mux.PaneInfo{}, false
}

func (c *Client) Spawn(opts mux.SpawnOptions) (mux.PaneInfo, error) {
	var info mux.PaneInfo
	if err := c.call("mux.spawn", opts, &info); err != nil {
		return mux.PaneInfo{}, err
	}
	if list, err := c.fetchList(); err == nil {
		c.cacheMu.Lock()
		c.panes = list
		c.cacheMu.Unlock()
	}
	return info, nil
}

func (c *Client) Write(paneID string, data []byte) error {
	return c.call("mux.write", map[string]string{
		"id":      paneID,
		"dataB64": base64.StdEncoding.EncodeToString(data),
	}, nil)
}

// WriteKeys sends keys as Bright's terminal gave them; the daemon knows which form the program
// in the pane asked for.
func (c *Client) WriteKeys(paneID string, raw []byte) error {
	err := c.call("mux.keys", map[string]string{
		"id":      paneID,
		"dataB64": base64.StdEncoding.EncodeToString(raw),
	}, nil)
	if err != nil && strings.Contains(err.Error(), "unknown daemon method") {
		return mux.ErrPlainKeysOnly
	}
	return err
}

func (c *Client) SendLine(paneID, text string, submit bool) error {
	// The mux.send_line call is for others: there the text waits for the owner's okay.
	_, err := c.Deliver(paneID, text, submit, true)
	return err
}

func (c *Client) Resize(paneID string, cols, rows int) error {
	if p, ok := c.Get(paneID); ok && p.Cols == cols && p.Rows == rows {
		return nil
	}
	if err := c.call("mux.resize", map[string]any{
		"id":   paneID,
		"cols": cols,
		"rows": rows,
	}, nil); err != nil {
		return err
	}
	c.cacheMu.Lock()
	for i := range c.panes {
		if c.panes[i].ID == paneID {
			c.panes[i].Cols = cols
			c.panes[i].Rows = rows
			break
		}
	}
	delete(c.snaps, paneID)
	c.cacheMu.Unlock()
	return nil
}

func (c *Client) Stop(paneID string) error {
	err := c.call("mux.stop", map[string]string{"id": paneID}, nil)
	if list, lerr := c.fetchList(); lerr == nil {
		c.cacheMu.Lock()
		c.panes = list
		c.cacheMu.Unlock()
	}
	return err
}

func (c *Client) Close(paneID string) error {
	err := c.call("mux.close", map[string]string{"id": paneID}, nil)
	c.cacheMu.Lock()
	delete(c.snaps, paneID)
	c.cacheMu.Unlock()
	if list, lerr := c.fetchList(); lerr == nil {
		c.cacheMu.Lock()
		c.panes = list
		c.cacheMu.Unlock()
	}
	return err
}

func (c *Client) SnapshotCells(paneID string, dst []vt.Cell) (vt.Snapshot, error) {
	return c.SnapshotCellsAt(paneID, 0, dst)
}

func (c *Client) SnapshotCellsAt(paneID string, scrollOffset int, dst []vt.Cell) (vt.Snapshot, error) {
	if scrollOffset < 0 {
		scrollOffset = 0
	}
	// Zero-network fast path: reuse cached snapshot only when epoch, dimensions, AND scrollOffset match!
	var liveEpoch uint64
	var liveCols, liveRows int
	if p, ok := c.Get(paneID); ok {
		liveEpoch = p.Epoch
		liveCols = p.Cols
		liveRows = p.Rows
	}
	c.cacheMu.RLock()
	if cached, ok := c.snaps[paneID]; ok && liveEpoch > 0 && cached.Epoch == liveEpoch &&
		cached.ScrollOffset == scrollOffset &&
		(liveCols == 0 || (cached.Cols == liveCols && cached.Rows == liveRows)) {
		c.cacheMu.RUnlock()
		return cached, nil
	}
	c.cacheMu.RUnlock()

	var wire snapshotWire
	if err := c.call("mux.snapshot_cells", map[string]any{"id": paneID, "scrollOffset": scrollOffset}, &wire); err != nil {
		return vt.Snapshot{}, err
	}
	cells, err := DecodeCells(wire.CellsB64, dst)
	if err != nil {
		return vt.Snapshot{}, err
	}
	snap := vt.Snapshot{
		Cols:          wire.Cols,
		Rows:          wire.Rows,
		CursorX:       wire.CursorX,
		CursorY:       wire.CursorY,
		CursorVisible: wire.CursorVisible,
		Title:         wire.Title,
		Epoch:         wire.Epoch,
		Scrollback:    wire.Scrollback,
		ScrollOffset:  wire.ScrollOffset,
		Cells:         cells,
	}
	c.cacheMu.Lock()
	c.snaps[paneID] = snap
	c.cacheMu.Unlock()
	return snap, nil
}

func (c *Client) SnapshotHistory(paneID string) (mux.PaneHistory, error) {
	var hist mux.PaneHistory
	if err := c.call("mux.snapshot_history", map[string]string{"id": paneID}, &hist); err != nil {
		return mux.PaneHistory{}, err
	}
	return hist, nil
}

func (c *Client) SnapshotText(paneID string) (string, error) {
	var res struct {
		Text string `json:"text"`
	}
	if err := c.call("mux.snapshot_text", map[string]string{"id": paneID}, &res); err != nil {
		return "", err
	}
	return res.Text, nil
}

func (c *Client) RecentLines(paneID string, n int) ([]string, error) {
	var res struct {
		Lines []string `json:"lines"`
	}
	if err := c.call("mux.recent_lines", map[string]any{"id": paneID, "n": n}, &res); err != nil {
		return nil, err
	}
	return res.Lines, nil
}

// --- pipeline.Runner implementation ---

func (c *Client) RunForTask(ctx context.Context, pipelineID, taskID string) (domain.Record, error) {
	rec, err := c.Start(ctx, pipeline.RunRequest{PipelineID: pipelineID, TaskID: taskID})
	if err != nil && strings.Contains(err.Error(), "unknown daemon method") {
		err = c.call("pipeline.run", map[string]string{"pipelineId": pipelineID, "taskId": taskID}, &rec)
	}
	return rec, err
}

// Start starts a pipeline with values in the daemon and answers when the run has ended.
func (c *Client) Start(_ context.Context, req pipeline.RunRequest) (domain.Record, error) {
	var rec domain.Record
	err := c.call("pipeline.start", req, &rec)
	return rec, err
}

func (c *Client) RunAsyncForTask(pipelineID, taskID string) {
	_ = c.call("pipeline.run_async", map[string]string{"pipelineId": pipelineID, "taskId": taskID}, nil)
}

func (c *Client) Advance(runID, note string) bool {
	var res struct {
		OK bool `json:"ok"`
	}
	if err := c.call("pipeline.advance", map[string]string{"runId": runID, "note": note}, &res); err != nil {
		return false
	}
	return res.OK
}

func (c *Client) Cancel(runID string) bool { return c.steerRun("pipeline.cancel", runID) }

// Pause and Resume are false when no run with this ID is active in the daemon.
func (c *Client) Pause(runID string) bool  { return c.steerRun("pipeline.pause", runID) }
func (c *Client) Resume(runID string) bool { return c.steerRun("pipeline.resume", runID) }

// Active is the IDs of the runs that the daemon is busy with. A daemon from before this method
// answers an error.
func (c *Client) Active() ([]string, error) {
	var ids []string
	err := c.call("pipeline.active", nil, &ids)
	return ids, err
}

func (c *Client) steerRun(method, runID string) bool {
	var res struct {
		OK bool `json:"ok"`
	}
	return c.call(method, map[string]string{"runId": runID}, &res) == nil && res.OK
}
