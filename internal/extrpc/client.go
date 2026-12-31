// Package extrpc implements Mabuchii's Wave 4 pure-data extension page RPC client,
// CanvasOps painter, and Unix-socket sideband protocol for stateful PTY tools.
package extrpc

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	okeymap "ofam.dev/o-tui/keymap"
	"ofam.dev/o-tui/value"
	"ofam.dev/o-tui/views"
)

const defaultCallTimeout, maxScanBuffer = 3 * time.Second, 4 * 1024 * 1024

type (
	RPCRequest struct {
		ID     uint64          `json:"id,omitempty"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params,omitempty"`
	}
	RPCResponse struct {
		ID    uint64          `json:"id,omitempty"`
		Data  json.RawMessage `json:"data,omitempty"`
		Error string          `json:"error,omitempty"`
	}
	PageSpec struct {
		ID           string            `json:"id,omitempty"`
		Title        string            `json:"title"`
		View         string            `json:"view,omitempty"`
		ViewRecord   json.RawMessage   `json:"viewRecord,omitempty"`
		Arrange      string            `json:"arrange,omitempty"`
		Bindings     []okeymap.Binding `json:"bindings,omitempty"`
		ShellGlobals []string          `json:"shellGlobals,omitempty"`
		Canvases     []string          `json:"canvases,omitempty"`
	}
	Row struct {
		ID       string         `json:"id"`
		ParentID string         `json:"parentId,omitempty"`
		Kind     string         `json:"kind,omitempty"`
		Title    string         `json:"title"`
		Ref      string         `json:"ref,omitempty"`
		Props    map[string]any `json:"props,omitempty"`
		Badges   []string       `json:"badges,omitempty"`
	}
	ReadParams struct {
		Viewport value.Size `json:"viewport,omitempty"`
		Offset   int        `json:"offset,omitempty"`
		Limit    int        `json:"limit,omitempty"`
		Search   string     `json:"search,omitempty"`
		Sort     string     `json:"sort,omitempty"`
	}
	ReadResult struct {
		Rows      []Row                      `json:"rows,omitempty"`
		FocusedID string                     `json:"focusedId,omitempty"`
		Total     int                        `json:"total,omitempty"`
		Offset    int                        `json:"offset,omitempty"`
		Canvases  map[string]views.CanvasOps `json:"canvases,omitempty"`
		Status    string                     `json:"status,omitempty"`
		Mode      string                     `json:"mode,omitempty"`
		Header    string                     `json:"header,omitempty"`
		Footer    string                     `json:"footer,omitempty"`
		Focus     value.NodeID               `json:"focus,omitempty"`
		Facts     *okeymap.Facts             `json:"facts,omitempty"`
	}
	ActionRequest struct {
		Action string         `json:"action"`
		Args   map[string]any `json:"args,omitempty"`
		RowID  string         `json:"rowId,omitempty"`
	}
	EffectSpec struct {
		Kind    string         `json:"kind"`
		Ref     string         `json:"ref,omitempty"`
		Action  string         `json:"action,omitempty"`
		Args    map[string]any `json:"args,omitempty"`
		Text    string         `json:"text,omitempty"`
		What    string         `json:"what,omitempty"`
		IsErr   bool           `json:"isErr,omitempty"`
		Title   string         `json:"title,omitempty"`
		Hint    string         `json:"hint,omitempty"`
		Arg     string         `json:"arg,omitempty"`
		Choices []PickChoice   `json:"choices,omitempty"`
	}
	PickChoice   struct{ ID, Label, Detail, Badge, Color string }
	ActionResult struct {
		Quit    bool         `json:"quit,omitempty"`
		Dirty   bool         `json:"dirty,omitempty"`
		Status  string       `json:"status,omitempty"`
		Effects []EffectSpec `json:"effects,omitempty"`
	}
	HostSyncMessage struct {
		Bindings map[string]string `json:"bindings,omitempty"`
		Theme    map[string]string `json:"theme,omitempty"`
	}
	SidebandMessage struct {
		Method   string            `json:"method"`
		ToolID   string            `json:"toolId,omitempty"`
		Title    string            `json:"title,omitempty"`
		Bindings []okeymap.Binding `json:"bindings,omitempty"`
		Facts    *okeymap.Facts    `json:"facts,omitempty"`
		Row      *Row              `json:"row,omitempty"`
		Effect   *EffectSpec       `json:"effect,omitempty"`
		Action   *ActionRequest    `json:"action,omitempty"`
		Sync     *HostSyncMessage  `json:"sync,omitempty"`
	}
	StartGate    func(ctx context.Context, binary string, args []string) error
	ClientConfig struct {
		Binary, Cwd string
		Args        []string
		Env         map[string]string
		Timeout     time.Duration
		Gate        StartGate
	}
	ioRes struct {
		b   []byte
		err error
	}
)

// Client is a strictly encapsulated NDJSON RPC client over stdio pipes. A call can take seconds, so
// calls holds up only other calls: Alive, LastError and Close never wait for the tool to answer.
type Client struct {
	calls   sync.Mutex // one call at a time; guards nextID
	mu      sync.Mutex // guards closeFn, alive and lastErr
	in      io.Writer
	sc      *bufio.Scanner
	closeFn func() error
	nextID  uint64
	timeout time.Duration
	alive   bool
	lastErr string
	gate    StartGate
	cwd     string
}

func NewPipeClient(in io.Writer, out io.Reader, closeFn func() error) *Client {
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 64*1024), maxScanBuffer)
	return &Client{in: in, sc: sc, closeFn: closeFn, timeout: defaultCallTimeout, alive: in != nil && out != nil}
}

// Start spawns `<binary> --mabuchii-api [args...]` with MABUCHII_API=1 and MAB_API=1.
func Start(ctx context.Context, cfg ClientConfig) (*Client, error) {
	bin := strings.TrimSpace(cfg.Binary)
	if bin == "" {
		return nil, errors.New("extrpc: binary is required")
	}
	fullArgs := append([]string(nil), cfg.Args...)
	if !slices.Contains(fullArgs, "--mabuchii-api") {
		fullArgs = append([]string{"--mabuchii-api"}, fullArgs...)
	}
	c := &Client{timeout: cmp.Or(cfg.Timeout, defaultCallTimeout), gate: cfg.Gate, cwd: strings.TrimSpace(cfg.Cwd)}
	if err := c.startProcess(ctx, bin, fullArgs, cfg.Env); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Client) startProcess(ctx context.Context, bin string, fullArgs []string, extraEnv map[string]string) error {
	if err := c.mayStart(ctx, bin, fullArgs); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, bin, fullArgs...)
	cmd.Dir, cmd.Env = c.cwd, append(append([]string(nil), os.Environ()...), "MABUCHII_API=1", "MAB_API=1")
	for k, v := range extraEnv {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	stdin, err1 := cmd.StdinPipe()
	stdout, err2 := cmd.StdoutPipe()
	if err := cmp.Or(err1, err2); err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return fmt.Errorf("extrpc: start %s: %w", bin, err)
	}
	c.in, c.sc, c.alive = stdin, bufio.NewScanner(stdout), true
	c.sc.Buffer(make([]byte, 64*1024), maxScanBuffer)
	c.closeFn = func() error {
		_ = stdin.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		return cmd.Wait()
	}
	return nil
}

func (c *Client) mayStart(ctx context.Context, binary string, args []string) error {
	if c.gate != nil {
		if err := c.gate(ctx, binary, args); err != nil {
			return err
		}
	}
	if domain.Env("NO_EXEC") == "1" {
		return fmt.Errorf("extrpc: %s blocked by MABUCHII_NO_EXEC=1", binary)
	}
	if c.cwd != "" {
		return domain.CheckCwd(c.cwd)
	}
	return nil
}

func (c *Client) Alive() bool       { c.mu.Lock(); defer c.mu.Unlock(); return c.alive }
func (c *Client) LastError() string { c.mu.Lock(); defer c.mu.Unlock(); return c.lastErr }

// note keeps what came of a call. A client that was closed meanwhile stays closed.
func (c *Client) note(lastErr string, alive bool) {
	c.mu.Lock()
	c.lastErr, c.alive = lastErr, c.alive && alive
	c.mu.Unlock()
}
func (c *Client) Close() error {
	c.mu.Lock()
	fn := c.closeFn
	c.alive, c.closeFn = false, nil
	c.mu.Unlock()
	if fn != nil {
		return fn()
	}
	return nil
}

func (c *Client) Spec(ctx context.Context) (out PageSpec, err error) {
	return out, c.call(ctx, "page.spec", nil, &out)
}
func (c *Client) Read(ctx context.Context, p ReadParams) (out ReadResult, err error) {
	return out, c.call(ctx, "page.read", p, &out)
}
func (c *Client) Do(ctx context.Context, req ActionRequest) (out ActionResult, err error) {
	return out, c.call(ctx, "page.do", req, &out)
}
func (c *Client) Sync(ctx context.Context, msg HostSyncMessage) error {
	return c.call(ctx, "host.sync", msg, nil)
}

func (c *Client) call(ctx context.Context, method string, params, dst any) error {
	c.calls.Lock()
	defer c.calls.Unlock()
	if !c.Alive() || c.in == nil || c.sc == nil {
		return errors.New("extrpc: client closed")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if _, ok := ctx.Deadline(); !ok && c.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.timeout)
		defer cancel()
	}
	c.nextID++
	req := RPCRequest{ID: c.nextID, Method: method}
	var err error
	if params != nil {
		if req.Params, err = json.Marshal(params); err != nil {
			return err
		}
	}
	line, err := json.Marshal(req)
	if err != nil {
		return err
	}
	ch := make(chan ioRes, 1)
	go func() {
		if _, werr := c.in.Write(append(line, '\n')); werr != nil {
			ch <- ioRes{err: werr}
		} else if !c.sc.Scan() {
			ch <- ioRes{err: cmp.Or(c.sc.Err(), io.EOF)}
		} else {
			ch <- ioRes{b: slices.Clone(c.sc.Bytes())}
		}
	}()
	var rawResp []byte
	select {
	case <-ctx.Done():
		err = ctx.Err()
	case r := <-ch:
		rawResp, err = r.b, r.err
	}
	if err != nil {
		c.note(err.Error(), false)
		return fmt.Errorf("extrpc: %s: %w", method, err)
	}
	var resp RPCResponse
	if err := json.Unmarshal(rawResp, &resp); err != nil {
		c.note(err.Error(), true)
		return err
	}
	if resp.Error != "" {
		c.note(resp.Error, true)
		return fmt.Errorf("extrpc: %s: %s", method, resp.Error)
	}
	c.note("", true)
	if dst != nil && len(resp.Data) > 0 && string(resp.Data) != "null" {
		return json.Unmarshal(resp.Data, dst)
	}
	return nil
}
