package daemon

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ofamtools/o-mdweb/webauth"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/signals"
	"ofam.dev/mabuchii/internal/web/webshare"
	"ofam.dev/o-hostkit/rpcpipe"
	"ofam.dev/o-term/vt"
)

// Client connects to a detached mabu daemon over a Unix domain socket.
// It implements BOTH mux.Backend and pipeline.Runner with zero-lag push-cached
// pane lists and epoch-keyed VT100 snapshot caching.
// Strictly encapsulated: zero exported fields.
type Client struct {
	sockPath string

	req    rpcpipe.Pipe
	bg     rpcpipe.Pipe // background polling RPCs (daemon.status, pipeline.active, mux.attend, mux.recent_lines)
	nextID atomic.Uint64

	subMu   sync.Mutex
	subConn net.Conn

	appSubMu      sync.Mutex
	appSubConn    net.Conn
	appSubStarted bool
	onAppKeys     func(keys []keymap.Key)

	cacheMu   sync.RWMutex
	panes     []mux.PaneInfo
	subagents []domain.Subagent
	joins     bool // the daemon sends the whole list of subagents; an older one does not
	snaps     map[string]vt.Snapshot
	onDirty   func(paneID string)
	notices   func(text string)
	pages     func(page string) // under appSubMu, like onAppKeys
	closed    atomic.Bool
}

// inputConnection opens its own request pipe lazily through callOn. Input
// does not need another subscriber, pane list or snapshot cache.
func (c *Client) inputConnection() *Client {
	return &Client{sockPath: c.sockPath}
}

// Dial connects to an already-running mabu daemon on sockPath.
func Dial(sockPath string) (*Client, error) {
	conn, err := net.DialTimeout("unix", sockPath, 800*time.Millisecond)
	if err != nil {
		return nil, err
	}
	c := &Client{
		sockPath: sockPath,
		snaps:    make(map[string]vt.Snapshot),
	}
	c.req.Attach(conn)
	if err := c.req.Greet(sockPath, firstAnswerWithin, ErrNoAnswer); err != nil {
		return nil, err
	}
	// Prime local pane list and live subagents immediately so first TUI frame is 0-RTT.
	if list, err := c.fetchList(); err == nil {
		c.cacheMu.Lock()
		c.setPanesLocked(list)
		c.cacheMu.Unlock()
	}
	if subs, err := c.fetchSubagents(); err == nil {
		c.cacheMu.Lock()
		c.subagents, c.joins = subs, hasState(subs)
		c.cacheMu.Unlock()
	}
	c.startSubscriber()
	return c, nil
}

// ErrNoAnswer is for a daemon that is there, but does not answer.
var ErrNoAnswer = errors.New("the mabuchii daemon does not answer")

// firstAnswerWithin is for the first call on a connection. Later ones can take long, for example
// one that waits for a pipeline.
var firstAnswerWithin = 10 * time.Second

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
				if ev.Event == "panes" || ev.Panes != nil {
					c.setPanesLocked(ev.Panes)
				} else if ev.Event == "dirty" && ev.PaneID != "" {
					for i := range c.panes {
						if c.panes[i].ID == ev.PaneID {
							c.panes[i].Epoch++
							break
						}
					}
				}
				if ev.Event == "subagents" {
					c.subagents, c.joins = ev.Subagents, ev.SubagentsJoined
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

func rpcCallTimeout(method string) time.Duration {
	switch method {
	case "daemon.upgrade", "daemon.move_data", "daemon.stop", "pipeline.start", "pipeline.run":
		return 0
	case "mux.deliver", "mux.send_line", "mux.attend", "mux.clear_and_deliver", "web.share_start", "agent.hook", "agent.event":
		return 20 * time.Second
	case "mux.spawn", "mux.stop", "mux.close":
		return 5 * time.Second
	default:
		return 3 * time.Second
	}
}

func (c *Client) callOn(pipe *rpcpipe.Pipe, method string, params any, out any) error {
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
	return pipe.Call(c.sockPath, &c.closed, firstAnswerWithin, ErrNoAnswer, c.nextID.Add(1), method, rawParams, rpcCallTimeout(method), out, refusedError)
}

func (c *Client) call(method string, params any, out any) error {
	return c.callOn(&c.req, method, params, out)
}

func (c *Client) callBg(method string, params any, out any) error {
	return c.callOn(&c.bg, method, params, out)
}

// Status queries daemon runtime status, PID, pane count, and active runs.
func (c *Client) Status() (Status, error) {
	var st Status
	err := c.callBg("daemon.status", nil, &st)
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

// WebLANURL returns the daemon's active LAN Web UI URL when web.listen_lan is enabled.
func (c *Client) WebLANURL() string {
	st, err := c.Status()
	if err != nil {
		return ""
	}
	return st.WebLANURL
}

// WebToken returns the daemon's active Web UI auth token from beside the DB or socket.
func (c *Client) WebToken() string {
	if st, err := c.Status(); err == nil {
		if tok := webauth.ReadAuthToken(st.DBPath); tok != "" {
			return tok
		}
	}
	return webauth.ReadAuthToken(c.sockPath)
}

// StartWebShare starts an ephemeral share tunnel on the daemon's Web server.
func (c *Client) StartWebShare(ttlMinutes int, password, provider string) (webshare.Status, error) {
	var st webshare.Status
	err := c.call("web.share_start", map[string]any{
		"ttlMinutes": ttlMinutes, "password": password, "provider": provider,
	}, &st)
	return st, err
}

// StopWebShare stops the daemon's active ephemeral share tunnel.
func (c *Client) StopWebShare() (webshare.Status, error) {
	var st webshare.Status
	err := c.call("web.share_stop", nil, &st)
	return st, err
}

// WebShareStatus returns the daemon's active ephemeral share tunnel status.
func (c *Client) WebShareStatus() (webshare.Status, error) {
	var st webshare.Status
	err := c.call("web.share_status", nil, &st)
	return st, err
}

// UpgradeDaemon requests an in-place zero-loss exec upgrade of the running
// daemon to exePath while keeping all live PTY panes and child processes alive.
func (c *Client) UpgradeDaemon(exePath string) (UpgradeResponse, error) {
	return c.askUpgrade(exePath, false)
}

// UpgradeAfterRelease is UpgradeDaemon, but while a release runs the daemon only says that it
// follows later (UpgradeResponse.Later). A daemon that is too old to know this upgrades at once.
func (c *Client) UpgradeAfterRelease(exePath string) (UpgradeResponse, error) {
	return c.askUpgrade(exePath, true)
}

func (c *Client) askUpgrade(exePath string, wait bool) (resp UpgradeResponse, err error) {
	err = c.call("daemon.upgrade", map[string]any{"exePath": exePath, "wait": wait}, &resp)
	return resp, err
}

// MoveDataOn has the daemon move its saved data on to its version, if that did not work before.
func (c *Client) MoveDataOn() error {
	return c.call("daemon.move_data", nil, nil)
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

// SendPage asks every open window to go to a page, and returns how many windows that are.
func (c *Client) SendPage(page string) (int, error) {
	var res struct {
		Delivered int `json:"delivered"`
	}
	err := c.call("app.page", map[string]string{"page": page}, &res)
	return res.Delivered, err
}

// SetPageCallback is for the pages that others send with SendPage. They come the same way as the
// keys, so only a window that has SetAppKeyCallback too hears of them.
func (c *Client) SetPageCallback(fn func(page string)) {
	c.appSubMu.Lock()
	defer c.appSubMu.Unlock()
	c.pages = fn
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
			c.appSubMu.Lock()
			keys, pages := c.onAppKeys, c.pages
			c.appSubMu.Unlock()
			switch {
			case ev.Event == "app_keys" && len(ev.Keys) > 0 && keys != nil:
				keys(ev.Keys)
			case ev.Event == "app_page" && pages != nil:
				pages(ev.Text)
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
	c.req.Close()
	c.bg.Close()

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

func (c *Client) fetchSubagents() ([]domain.Subagent, error) {
	var list []domain.Subagent
	if err := c.call("mux.subagents", nil, &list); err != nil {
		return nil, err
	}
	return list, nil
}

// ListSubagents asks the daemon for its list now. joined is false for an older daemon, which
// leaves out the child panes.
func (c *Client) ListSubagents() (list []domain.Subagent, joined bool, err error) {
	if list, err = c.fetchSubagents(); err != nil {
		return nil, false, err
	}
	return list, c.JoinsSubagents() || hasState(list), nil
}

// JoinsSubagents reports whether Subagents is the whole list, child panes too.
func (c *Client) JoinsSubagents() bool {
	c.cacheMu.RLock()
	defer c.cacheMu.RUnlock()
	return c.joins
}

func hasState(list []domain.Subagent) bool {
	return slices.ContainsFunc(list, func(s domain.Subagent) bool { return s.State != "" })
}

// Subagents returns the push-cached live ephemeral subagents without making a daemon RPC.
func (c *Client) Subagents() []domain.Subagent {
	c.cacheMu.RLock()
	out := append([]domain.Subagent(nil), c.subagents...)
	c.cacheMu.RUnlock()
	return out
}

func (c *Client) List() []mux.PaneInfo {
	c.cacheMu.RLock()
	out := append([]mux.PaneInfo(nil), c.panes...)
	c.cacheMu.RUnlock()
	return out
}

// CachedGet returns paneID from the push-cached pane list without making a daemon RPC.
func (c *Client) CachedGet(paneID string) (mux.PaneInfo, bool) {
	c.cacheMu.RLock()
	for _, p := range c.panes {
		if p.ID == paneID {
			c.cacheMu.RUnlock()
			return p, true
		}
	}
	c.cacheMu.RUnlock()
	return mux.PaneInfo{}, false
}

func (c *Client) Get(paneID string) (mux.PaneInfo, bool) {
	if p, ok := c.CachedGet(paneID); ok {
		return p, true
	}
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
		return mux.PaneInfo{}, domain.AsOffLimits(err)
	}
	if list, err := c.fetchList(); err == nil {
		c.cacheMu.Lock()
		c.setPanesLocked(list)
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

// WriteKeys sends keys as Mabuchii's terminal gave them; the daemon knows which form the program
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
	if p, ok := c.CachedGet(paneID); ok && p.Cols == cols && p.Rows == rows {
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
		c.setPanesLocked(list)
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
		c.setPanesLocked(list)
		c.cacheMu.Unlock()
	}
	return err
}

// PrunePanes evicts cached VT snapshots for any pane ID not present in live.
func (c *Client) PrunePanes(live map[string]struct{}) {
	c.cacheMu.Lock()
	c.pruneSnapsLocked(live)
	c.cacheMu.Unlock()
}

// SnapshotCacheLen reports the number of cached pane VT snapshots currently retained.
func (c *Client) SnapshotCacheLen() int {
	c.cacheMu.RLock()
	n := len(c.snaps)
	c.cacheMu.RUnlock()
	return n
}

func (c *Client) pruneSnapsLocked(live map[string]struct{}) {
	if len(c.snaps) == 0 {
		return
	}
	for id := range c.snaps {
		if _, ok := live[id]; !ok {
			delete(c.snaps, id)
		}
	}
}

func (c *Client) setPanesLocked(panes []mux.PaneInfo) {
	c.panes = panes
	if len(c.snaps) == 0 {
		return
	}
	if len(panes) == 0 {
		clear(c.snaps)
		return
	}
	live := make(map[string]struct{}, len(panes))
	for _, p := range panes {
		live[p.ID] = struct{}{}
	}
	c.pruneSnapsLocked(live)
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
	if p, ok := c.CachedGet(paneID); ok {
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
	if wire.CellLinksB64 != "" && len(wire.Links) > 0 {
		if err := vt.DecodeCellLinks(wire.CellLinksB64, cells); err != nil {
			return vt.Snapshot{}, err
		}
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
		Links:         wire.Links,
	}
	c.cacheMu.Lock()
	c.snaps[paneID] = snap
	for i := range c.panes {
		if c.panes[i].ID == paneID {
			if c.panes[i].Epoch == liveEpoch {
				c.panes[i].Epoch = snap.Epoch
			} else if c.panes[i].Epoch == snap.Epoch {
				c.panes[i].Epoch = snap.Epoch + 1
			}
			break
		}
	}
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
	if err := c.callBg("mux.recent_lines", map[string]any{"id": paneID, "n": n}, &res); err != nil {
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
	err := c.callBg("pipeline.active", nil, &ids)
	return ids, err
}

// FreshAgent has a step that waits for its agent done by a new one.
func (c *Client) FreshAgent(runID, stepID, note string) error {
	return c.call("pipeline.fresh_agent", map[string]string{"runId": runID, "stepId": stepID, "note": note}, nil)
}

func (c *Client) steerRun(method, runID string) bool {
	var res struct {
		OK bool `json:"ok"`
	}
	return c.call(method, map[string]string{"runId": runID}, &res) == nil && res.OK
}
