package extrpc

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
	okeymap "ofam.dev/o-tui/keymap"
	"ofam.dev/o-tui/value"
	"ofam.dev/o-tui/views"
)

// startFakeServeBright runs an in-process server matching ochazuke-v3's ServeBright NDJSON protocol.
func startFakeServeBright(t *testing.T, handler func(req RPCRequest) RPCResponse) *Client {
	t.Helper()
	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()
	go func() {
		defer s2cW.Close()
		sc := bufio.NewScanner(c2sR)
		sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
		enc := json.NewEncoder(s2cW)
		for sc.Scan() {
			var req RPCRequest
			if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
				_ = enc.Encode(RPCResponse{Error: err.Error()})
				continue
			}
			resp := handler(req)
			resp.ID = req.ID
			if err := enc.Encode(resp); err != nil {
				return
			}
		}
	}()
	cl := NewPipeClient(c2sW, s2cR, func() error {
		_ = c2sW.Close()
		_ = c2sR.Close()
		_ = s2cR.Close()
		return nil
	})
	t.Cleanup(func() { _ = cl.Close() })
	return cl
}

func mustRaw(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestClientServeBrightRoundTrip(t *testing.T) {
	var synced HostSyncMessage
	var lastRead ReadParams
	cl := startFakeServeBright(t, func(req RPCRequest) RPCResponse {
		switch req.Method {
		case "page.spec":
			return RPCResponse{Data: mustRaw(t, PageSpec{
				ID: "o-json-v3", Title: "o-json-v3 · demo.json", Arrange: "outline",
				Canvases: []string{"mermaid"},
				Bindings: []okeymap.Binding{{ID: "b1", Key: "r", Mode: "normal", Action: "struct.rename"}},
			})}
		case "page.read":
			_ = json.Unmarshal(req.Params, &lastRead)
			return RPCResponse{Data: mustRaw(t, ReadResult{
				Rows:      []Row{{ID: "$.name", Kind: "json_schema", Title: "name", Badges: []string{"string"}}},
				FocusedID: "$.name", Total: 500, Offset: lastRead.Offset, Mode: "structure", Status: "ready",
			})}
		case "page.do":
			var ar ActionRequest
			_ = json.Unmarshal(req.Params, &ar)
			return RPCResponse{Data: mustRaw(t, ActionResult{
				Dirty:   true,
				Status:  "ran " + ar.Action,
				Effects: []EffectSpec{{Kind: "copy", Text: ".items[]", What: "jq filter"}},
			})}
		case "host.sync":
			_ = json.Unmarshal(req.Params, &synced)
			return RPCResponse{Data: mustRaw(t, map[string]bool{"ok": true})}
		default:
			return RPCResponse{Error: "unknown method: " + req.Method}
		}
	})

	ctx := context.Background()
	spec, err := cl.Spec(ctx)
	if err != nil || spec.ID != "o-json-v3" || spec.Arrange != "outline" {
		t.Fatalf("Spec = %+v, err=%v", spec, err)
	}
	res, err := cl.Read(ctx, ReadParams{Viewport: value.Size{W: 120, H: 40}, Offset: 100, Limit: 50, Search: "na", Sort: "asc"})
	if err != nil || len(res.Rows) != 1 || res.Total != 500 || lastRead.Offset != 100 || lastRead.Search != "na" {
		t.Fatalf("Read = %+v (params=%+v), err=%v", res, lastRead, err)
	}
	actRes, err := cl.Do(ctx, ActionRequest{Action: "yank.jq", RowID: "$.name"})
	if err != nil || !actRes.Dirty || len(actRes.Effects) != 1 || actRes.Effects[0].Kind != "copy" {
		t.Fatalf("Do = %+v, err=%v", actRes, err)
	}
	if err := cl.Sync(ctx, HostSyncMessage{Bindings: map[string]string{"struct.rename": "alt+r"}}); err != nil {
		t.Fatalf("Sync err=%v", err)
	}
	if synced.Bindings["struct.rename"] != "alt+r" {
		t.Fatalf("expected synced binding alt+r, got %+v", synced)
	}
}

func TestStartRespectsStartGateAndNoExec(t *testing.T) {
	called := false
	var gotArgs []string
	_, err := Start(context.Background(), ClientConfig{
		Binary: "o-json-v3",
		Args:   []string{"data.json"},
		Gate: func(_ context.Context, binary string, args []string) error {
			called = true
			gotArgs = args
			return io.EOF
		},
	})
	if err == nil || !called {
		t.Fatalf("expected StartGate rejection, called=%v err=%v", called, err)
	}
	if len(gotArgs) != 2 || gotArgs[0] != "--mabuchii-api" || gotArgs[1] != "data.json" {
		t.Fatalf("expected --mabuchii-api prepended, got %v", gotArgs)
	}

	t.Setenv("MABUCHII_NO_EXEC", "1")
	if _, err := Start(context.Background(), ClientConfig{Binary: "o-json-v3"}); err == nil {
		t.Fatal("expected MABUCHII_NO_EXEC=1 to block subprocess start")
	}
}

func TestPaintCanvasOpsRendersLinesMarksAndFocus(t *testing.T) {
	scr := render.NewScreen(40, 12)
	pal := render.DefaultPalette()
	scr.BeginFrame(pal.Bg)
	ops := views.CanvasOps{
		Name: "mermaid",
		Lines: []views.CanvasLine{
			{X1: 4, Y1: 2, X2: 10, Y2: 6, Style: value.Style{Tone: "muted"}},
		},
		Marks: []views.CanvasMark{
			{X: 2, Y: 1, Run: views.TextRun{Text: "[Alpha]", Style: value.Style{Tone: "accent"}}, Target: value.ScopeRef{Ref: value.Ref{Kind: "mermaid_node", ID: "A"}}},
			{X: 8, Y: 7, Run: views.TextRun{Text: "[Beta]", Style: value.Style{Tone: "text"}}, Target: value.ScopeRef{Ref: value.Ref{Kind: "mermaid_node", ID: "B"}}},
		},
	}
	PaintCanvasOps(scr, render.Rect{X: 1, Y: 1, W: 30, H: 10}, ops, pal, pal.Bg, 0, 0, "A")

	// Focused mark "A" starts at (1+2, 1+1) = (3, 2) with Focus color.
	cA := scr.CellAt(3, 2)
	if cA.Rune != '[' || cA.FG != pal.Focus || cA.BG != pal.FocusBg || cA.Attrs&vt.AttrBold == 0 {
		t.Fatalf("expected focused mark '[' at (3,2), got %+v", cA)
	}
	// Connector arrow terminates at (1+10, 1+6) = (11, 7) with '▼'.
	if cArrow := scr.CellAt(11, 7); cArrow.Rune != '▼' {
		t.Fatalf("expected connector arrow '▼' at (11,7), got %q", cArrow.Rune)
	}
}

func TestSidebandUnixSocketRoundTrip(t *testing.T) {
	sb, err := ListenSideband("")
	if err != nil {
		t.Fatalf("ListenSideband: %v", err)
	}
	defer sb.Close()

	conn, err := net.Dial("unix", sb.State().SocketPath)
	if err != nil {
		t.Fatalf("dial sideband: %v", err)
	}
	defer conn.Close()

	enc := json.NewEncoder(conn)
	_ = enc.Encode(SidebandMessage{
		Method:   "tool.hello",
		ToolID:   "lazygit",
		Title:    "Lazygit",
		Bindings: []okeymap.Binding{{ID: "lg.commit", Key: "c", Mode: "normal", Action: "git.commit"}},
	})
	_ = enc.Encode(SidebandMessage{
		Method: "tool.facts",
		Facts:  &okeymap.Facts{MinorModes: []string{"minor.git"}},
		Row:    &Row{ID: "commit-1", Kind: "git_commit", Title: "Fix parser", Props: map[string]any{"sha": "abc123"}},
	})
	_ = enc.Encode(SidebandMessage{
		Method: "tool.effect",
		Effect: &EffectSpec{Kind: "open", Ref: "task:t-1"},
	})

	var fx []EffectSpec
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		st := sb.State()
		fx = append(fx, sb.DrainEffects()...)
		if st.Connected && st.ToolID == "lazygit" && st.Row != nil && st.Row.ID == "commit-1" && len(fx) >= 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	st := sb.State()
	if !st.Connected || st.ToolID != "lazygit" || st.Title != "Lazygit" || st.Row == nil || st.Row.ID != "commit-1" {
		t.Fatalf("unexpected sideband state: %+v", st)
	}
	fx = append(fx, sb.DrainEffects()...)
	if len(fx) != 1 || fx[0].Kind != "open" || fx[0].Ref != "task:t-1" {
		t.Fatalf("unexpected drained effects: %+v", fx)
	}

	// Verify host.do and host.sync reach the connected PTY tool.
	sc := bufio.NewScanner(conn)
	if err := sb.SendDo(ActionRequest{Action: "git.commit", RowID: "commit-1"}); err != nil {
		t.Fatalf("SendDo: %v", err)
	}
	if err := sb.SendSync(HostSyncMessage{Bindings: map[string]string{"git.commit": "alt+c"}}); err != nil {
		t.Fatalf("SendSync: %v", err)
	}
	var gotDo, gotSync SidebandMessage
	if !sc.Scan() || json.Unmarshal(sc.Bytes(), &gotDo) != nil || gotDo.Method != "host.do" || gotDo.Action.Action != "git.commit" {
		t.Fatalf("unexpected host.do message: %+v", gotDo)
	}
	if !sc.Scan() || json.Unmarshal(sc.Bytes(), &gotSync) != nil || gotSync.Method != "host.sync" || gotSync.Sync.Bindings["git.commit"] != "alt+c" {
		t.Fatalf("unexpected host.sync message: %+v", gotSync)
	}
}
