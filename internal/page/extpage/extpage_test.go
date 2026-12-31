package extpage

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"iter"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/extrpc"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	okeymap "ofam.dev/o-tui/keymap"
	"ofam.dev/o-tui/value"
	"ofam.dev/o-tui/views"
)

type fakeSnap struct {
	records map[domain.Ref]domain.Record
	panes   []domain.Record
	alive   map[string]bool
	ver     int64
	flags   map[string]bool
}

func (f *fakeSnap) Records(kind string) iter.Seq[domain.Record] {
	return slices.Values([]domain.Record{})
}
func (f *fakeSnap) Record(ref domain.Ref) (domain.Record, bool) {
	r, ok := f.records[ref]
	return r, ok
}
func (f *fakeSnap) Latest(string, int) []domain.Record { return nil }
func (f *fakeSnap) Find(kind, _ string) []domain.Record {
	var out []domain.Record
	for _, r := range f.records {
		if r.Kind == kind {
			out = append(out, r)
		}
	}
	return out
}
func (f *fakeSnap) Schemas() []domain.NounSchema                 { return nil }
func (f *fakeSnap) Count(string) int                             { return 0 }
func (f *fakeSnap) Text(domain.Record, string) string            { return "" }
func (f *fakeSnap) Current(ref domain.Ref) (domain.Record, bool) { return f.Record(ref) }
func (f *fakeSnap) Style(string) (string, string)                { return "◆", "cyan" }
func (f *fakeSnap) LivePanes() iter.Seq[domain.Record]           { return slices.Values(f.panes) }
func (f *fakeSnap) Workspace(string) []page.Pane                 { return nil }
func (f *fakeSnap) Artifacts(string, string) []domain.Record     { return nil }
func (f *fakeSnap) Starred(domain.Record) bool                   { return false }
func (f *fakeSnap) Now() time.Time                               { return time.Now() }
func (f *fakeSnap) TaskTitle(string) string                      { return "" }
func (f *fakeSnap) PaneTitle(string) string                      { return "" }
func (f *fakeSnap) ProjectMark(domain.Record) page.ProjectMark   { return page.ProjectMark{} }
func (f *fakeSnap) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return nil, render.DotRenderOptions{}
}
func (f *fakeSnap) FocusedDot() (domain.DotSpec, bool) { return domain.DotSpec{}, false }
func (f *fakeSnap) Pages() iter.Seq2[string, string]   { return func(func(string, string) bool) {} }
func (f *fakeSnap) Search() string                     { return "" }
func (f *fakeSnap) Flag(id string, fb bool) bool {
	if v, ok := f.flags[id]; ok {
		return v
	}
	return fb
}
func (f *fakeSnap) Steps(domain.Record) []page.Step         { return nil }
func (f *fakeSnap) Run(domain.Record) page.RunInfo          { return page.RunInfo{} }
func (f *fakeSnap) FilterMode(string) domain.FilterModeSpec { return domain.FilterModeSpec{} }
func (f *fakeSnap) RecentLines(string, int) []string        { return nil }
func (f *fakeSnap) PaneAlive(id string) bool                { return f.alive[id] }
func (f *fakeSnap) LinkedTasks(domain.Ref) []string         { return nil }
func (f *fakeSnap) Relations(string) []domain.Relation      { return nil }
func (f *fakeSnap) TrackedTasks(domain.Ref) []string        { return nil }
func (f *fakeSnap) Replying() (domain.Ref, bool)            { return domain.Ref{}, false }
func (f *fakeSnap) Version() int64                          { return f.ver }
func (f *fakeSnap) Epoch() int64                            { return f.ver }
func (f *fakeSnap) Graph(domain.Ref, int) page.Graph        { return page.Graph{} }
func (f *fakeSnap) Label(ref domain.Ref) string             { return ref.ID }
func (f *fakeSnap) Projects(domain.Ref) []domain.Record     { return nil }
func (f *fakeSnap) MainSize() (int, int, int)               { return 120, 40, 120 }
func (f *fakeSnap) TaskTree() []domain.Record               { return nil }

func makePipeRPC(t *testing.T, fn func(extrpc.RPCRequest) extrpc.RPCResponse) *extrpc.Client {
	t.Helper()
	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()
	go func() {
		defer s2cW.Close()
		sc := bufio.NewScanner(c2sR)
		sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
		enc := json.NewEncoder(s2cW)
		for sc.Scan() {
			var req extrpc.RPCRequest
			if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
				continue
			}
			resp := fn(req)
			resp.ID = req.ID
			if err := enc.Encode(resp); err != nil {
				return
			}
		}
	}()
	cl := extrpc.NewPipeClient(c2sW, s2cR, func() error { _ = c2sW.Close(); _ = c2sR.Close(); return s2cR.Close() })
	t.Cleanup(func() { _ = cl.Close() })
	return cl
}

func rawJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestExtensionPageWindowedReadCanvasFactsEffectsAndLiveRemap(t *testing.T) {
	realTask := domain.Record{Kind: "task", ID: "t-42", Props: map[string]any{"title": "Real Linked Task"}}
	snap := &fakeSnap{
		records: map[domain.Ref]domain.Record{
			realTask.Ref():                       realTask,
			{Kind: "binding", ID: "global.quit"}: {Kind: "binding", ID: "global.quit", Props: map[string]any{"key": "q", "mode": "normal", "action": "app.quit", "enabled": true}},
		},
		alive: map[string]bool{},
		ver:   1,
		flags: map[string]bool{SettingAsync: false}, // each call answers before Do returns
	}

	var readOffsets []int
	var syncedBindings map[string]string
	cl := makePipeRPC(t, func(req extrpc.RPCRequest) extrpc.RPCResponse {
		switch req.Method {
		case "page.spec":
			return extrpc.RPCResponse{Data: rawJSON(t, extrpc.PageSpec{
				ID: "o-mmd-v3", Title: "Mermaid Diagram", Arrange: "outline", Canvases: []string{"mermaid"},
				Bindings: []okeymap.Binding{
					{ID: "mmd.quit", Key: "q", Mode: "normal", Action: "mmd.close", Label: "Close diagram"},
				},
			})}
		case "page.read":
			var p extrpc.ReadParams
			_ = json.Unmarshal(req.Params, &p)
			readOffsets = append(readOffsets, p.Offset)
			rows := make([]extrpc.Row, 0, 200)
			for i := 0; i < 200 && p.Offset+i < 350; i++ {
				id := fmt.Sprintf("node-%d", p.Offset+i)
				ref := ""
				if p.Offset+i == 1 {
					ref = "task:t-42"
				}
				rows = append(rows, extrpc.Row{
					ID: id, Kind: "mermaid_node", Title: "Node " + id, Ref: ref,
					Badges: []string{"rect"}, Props: map[string]any{"shape": "rect", "idx": p.Offset + i},
				})
			}
			return extrpc.RPCResponse{Data: rawJSON(t, extrpc.ReadResult{
				Rows: rows, Total: 350, Offset: p.Offset, Mode: "split", Status: "ok",
				Facts: &okeymap.Facts{MinorModes: []string{"minor.mermaid"}},
				Canvases: map[string]views.CanvasOps{
					"mermaid": {
						Name:  "mermaid",
						Lines: []views.CanvasLine{{X1: 2, Y1: 1, X2: 8, Y2: 4}},
						Marks: []views.CanvasMark{{X: 1, Y: 0, Run: views.TextRun{Text: "[Start]"}, Target: value.ScopeRef{Ref: value.Ref{Kind: "mermaid_node", ID: "node-0"}}}},
					},
				},
			})}
		case "page.do":
			return extrpc.RPCResponse{Data: rawJSON(t, extrpc.ActionResult{
				Status: "dispatched",
				Effects: []extrpc.EffectSpec{
					{Kind: "open", Ref: "task:t-42"},
					{Kind: "run", Action: "task.complete", Args: map[string]any{"id": "t-42"}},
					{Kind: "status", Text: "Saved"},
					{Kind: "copy", Text: "flowchart TD", What: "mermaid"},
					{Kind: "pick", Title: "Pick shape", Action: "shape.set", Arg: "shape", Choices: []extrpc.PickChoice{{ID: "rect", Label: "Rect"}}},
					{Kind: "ask", Action: "task.create", Args: map[string]any{"title": "Follow-up"}},
				},
			})}
		case "host.sync":
			var msg extrpc.HostSyncMessage
			_ = json.Unmarshal(req.Params, &msg)
			syncedBindings = msg.Bindings
			return extrpc.RPCResponse{Data: rawJSON(t, map[string]bool{"ok": true})}
		}
		return extrpc.RPCResponse{Error: "unknown"}
	})

	p := Spec().New().(*Page)
	defer p.Close()
	p.AttachClient(cl, snap)
	p.Do(page.Settle{W: 100, H: 30}, snap)

	// 1. Virtual Inspector Facts + MinorModes on row 0.
	f0 := p.Facts(snap)
	if !f0.HasFocused || f0.Focused.Kind != "mermaid_node" || f0.Focused.ID != "node-0" {
		t.Fatalf("expected virtual focused record node-0, got %+v", f0.Focused)
	}
	if !slices.Contains(f0.MinorModes, "minor.tool.o-mmd-v3") || !slices.Contains(f0.MinorModes, "minor.mermaid") {
		t.Fatalf("expected minor.tool.o-mmd-v3 + minor.mermaid, got %v", f0.MinorModes)
	}

	// 2. Real store record surfaced when Row.Ref matches store.
	p.Do(page.Select{Index: 1}, snap)
	f1 := p.Facts(snap)
	if !f1.HasFocused || f1.Focused.Kind != "task" || f1.Focused.ID != "t-42" || f1.Focused.Title() != "Real Linked Task" {
		t.Fatalf("expected real linked task:t-42 on row 1, got %+v", f1.Focused)
	}

	// 3. Draw paints CanvasOps onto screen without panicking.
	scr := render.NewScreen(100, 30)
	scr.BeginFrame(render.DefaultPalette().Bg)
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: 100, H: 30}, Palette: render.DefaultPalette(), Live: true}, snap)

	// 4. Windowed pagination triggers second page.read with offset > 0 when scrolling near window end.
	p.Do(page.Select{Index: 185}, snap)
	if len(readOffsets) < 2 || readOffsets[len(readOffsets)-1] == 0 {
		t.Fatalf("expected windowed offset advance, got readOffsets=%v", readOffsets)
	}

	// 5. All 6 EffectSpec kinds translate cleanly into Mabuchii page.Effects.
	fx := p.DoToolAction("export", nil, snap)
	if len(fx) != 6 {
		t.Fatalf("expected 6 translated effects, got %d: %#v", len(fx), fx)
	}
	if _, ok := fx[0].(page.Open); !ok {
		t.Fatalf("fx[0] want page.Open, got %T", fx[0])
	}
	if _, ok := fx[1].(page.Run); !ok {
		t.Fatalf("fx[1] want page.Run, got %T", fx[1])
	}
	if _, ok := fx[2].(page.Status); !ok {
		t.Fatalf("fx[2] want page.Status, got %T", fx[2])
	}
	if _, ok := fx[3].(page.Copy); !ok {
		t.Fatalf("fx[3] want page.Copy, got %T", fx[3])
	}
	if _, ok := fx[4].(page.Pick); !ok {
		t.Fatalf("fx[4] want page.Pick, got %T", fx[4])
	}
	if _, ok := fx[5].(page.Ask); !ok {
		t.Fatalf("fx[5] want page.Ask, got %T", fx[5])
	}

	// 6. Clash detection finds global `q` encroachment and 1-key remap pushes `host.sync` without restart.
	if len(p.Clashes()) == 0 || p.Clashes()[0].Key != "q" {
		t.Fatalf("expected clash on key 'q', got %+v", p.Clashes())
	}
	promptFx := p.Do(page.Command{Name: "remap_clash"}, snap)
	if len(promptFx) != 1 {
		t.Fatalf("expected remap Prompt effect, got %#v", promptFx)
	}
	pr, ok := promptFx[0].(page.Prompt)
	if !ok || pr.Arg != "apply_remap" || pr.Initial == "" {
		t.Fatalf("unexpected remap prompt: %+v", promptFx[0])
	}
	applyFx := p.Do(page.Command{Name: "apply_remap", Arg: pr.Initial}, snap)
	if len(applyFx) < 2 {
		t.Fatalf("expected persist + status effects from apply_remap, got %#v", applyFx)
	}
	if syncedBindings["mmd.close"] != pr.Initial {
		t.Fatalf("expected live host.sync with remapped key %q, got %+v", pr.Initial, syncedBindings)
	}
	if !cl.Alive() {
		t.Fatal("expected extension client to remain alive without restart after remap")
	}
	if len(p.Clashes()) != 0 {
		t.Fatalf("expected 0 clashes after remap to open key %q, got %+v", pr.Initial, p.Clashes())
	}

	// 7. A stored remap survives opening the page again, under whatever ID, and the next remap changes that record.
	stored := domain.Record{Kind: "binding", ID: "catalog.id", Props: map[string]any{"key": "alt+z", "mode": "minor.tool.o-mmd-v3", "action": "mmd.close", "enabled": true}}
	snap.records[stored.Ref()] = stored
	p.AttachClient(newKeyClient(t, &syncedBindings), snap)
	if syncedBindings["mmd.close"] != "alt+z" || len(p.Clashes()) != 0 {
		t.Fatalf("kept remap: synced %+v, clashes %+v", syncedBindings, p.Clashes())
	}
	stored.Props["key"] = "q" // the key of the tool again: that is no remap, and it clashes
	if p.AttachClient(newKeyClient(t, &syncedBindings), snap); len(p.Clashes()) != 1 {
		t.Fatalf("own binding counted twice or not at all: %+v", p.Clashes())
	}
	p.Do(page.Command{Name: "remap_clash"}, snap)
	if fx := p.Do(page.Command{Name: "apply_remap", Arg: "alt+y"}, snap); fx[0].(page.Patch).Ref != stored.Ref() || len(p.Clashes()) != 0 {
		t.Fatalf("remap with the old record still loaded: %+v, clashes %+v", fx, p.Clashes())
	}
}

func newKeyClient(t *testing.T, synced *map[string]string) *extrpc.Client {
	return makePipeRPC(t, func(req extrpc.RPCRequest) extrpc.RPCResponse {
		switch req.Method {
		case "page.spec":
			return extrpc.RPCResponse{Data: rawJSON(t, extrpc.PageSpec{ID: "o-mmd-v3", Title: "Mermaid", Bindings: []okeymap.Binding{{Key: "q", Action: "mmd.close"}}})}
		case "host.sync":
			var msg extrpc.HostSyncMessage
			_ = json.Unmarshal(req.Params, &msg)
			*synced = msg.Bindings
		}
		return extrpc.RPCResponse{}
	})
}

func TestPTYFallbackPageSpawnTerminalExitRestartAndSideband(t *testing.T) {
	snap := &fakeSnap{
		records: map[domain.Ref]domain.Record{
			{Kind: "page", ID: "pg-htop"}: {
				Kind: "page", ID: "pg-htop",
				Props: map[string]any{"title": "Process Monitor", "pageKind": "pane", "command": "htop"},
			},
		},
		alive: map[string]bool{},
		ver:   1,
	}

	p := Spec().New().(*Page)
	defer p.Close()

	// 1. Opening a `pageKind: "pane"` page spawns a shell pane with MAB_SIDEBAND + MABUCHII_SIDEBAND env.
	fx := p.Do(page.Show{Record: snap.records[domain.Ref{Kind: "page", ID: "pg-htop"}]}, snap)
	if len(fx) != 1 {
		t.Fatalf("expected pane.spawn effect, got %#v", fx)
	}
	runFx, ok := fx[0].(page.Run)
	if !ok || runFx.Action != "pane.spawn" {
		t.Fatalf("expected page.Run pane.spawn, got %#v", fx[0])
	}
	envMap, _ := runFx.Args["env"].(map[string]any)
	sock, _ := envMap["MAB_SIDEBAND"].(string)
	if sock == "" || envMap["MABUCHII_SIDEBAND"] != sock {
		t.Fatalf("expected MAB_SIDEBAND and MABUCHII_SIDEBAND socket path, got %+v", envMap)
	}

	// 2. Once pane appears live, Draw invokes Canvas.Terminal for that pane.
	snap.panes = []domain.Record{{Kind: "pane", ID: "pane-1", Props: map[string]any{"title": "Process Monitor", "pageId": "pg-htop"}}}
	snap.alive["pane-1"] = true
	p.Do(page.Settle{W: 100, H: 30}, snap)

	var gotTerm []page.Terminal
	scr := render.NewScreen(100, 30)
	scr.BeginFrame(render.DefaultPalette().Bg)
	p.Draw(page.Canvas{
		Screen: scr, Area: render.Rect{W: 100, H: 30}, Palette: render.DefaultPalette(), Live: true,
		Terminal: func(term page.Terminal) { gotTerm = append(gotTerm, term) },
	}, snap)
	if len(gotTerm) != 1 || gotTerm[0].Pane != "pane-1" || !gotTerm[0].Focused {
		t.Fatalf("expected Canvas.Terminal for pane-1, got %+v", gotTerm)
	}

	// 3. Connect sideband client and verify live facts, effects, and host.do forwarding.
	conn, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatalf("dial sideband: %v", err)
	}
	defer conn.Close()
	enc := json.NewEncoder(conn)
	_ = enc.Encode(extrpc.SidebandMessage{Method: "tool.hello", ToolID: "htop", Title: "htop Live"})
	_ = enc.Encode(extrpc.SidebandMessage{Method: "tool.facts", Row: &extrpc.Row{ID: "pid-99", Kind: "process", Title: "gopls"}})
	_ = enc.Encode(extrpc.SidebandMessage{Method: "tool.effect", Effect: &extrpc.EffectSpec{Kind: "status", Text: "Signal sent"}})

	deadline := time.Now().Add(2 * time.Second)
	var drained []page.Effect
	for time.Now().Before(deadline) { // one frame after the other, until all three came in
		drained = append(drained, p.Do(page.Settle{W: 100, H: 30}, snap)...)
		if f := p.Facts(snap); f.HasFocused && f.Focused.ID == "pid-99" && len(drained) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	f := p.Facts(snap)
	if !f.HasFocused || f.Focused.ID != "pid-99" || !slices.Contains(f.MinorModes, "minor.tool.htop") {
		t.Fatalf("expected sideband facts for pid-99 + minor.tool.htop, got focused=%+v minors=%v", f.Focused, f.MinorModes)
	}
	if len(drained) != 1 || !strings.Contains(fmt.Sprint(drained[0]), "Signal sent") {
		t.Fatalf("expected drained sideband status effect, got %#v", drained)
	}

	// 4. Pane exit marks ptyExited=true and pressing `r` restarts cleanly.
	snap.alive["pane-1"] = false
	p.Do(page.Settle{W: 100, H: 30}, snap)
	if p.Facts(snap).Extra["ptyExited"] != "true" {
		t.Fatalf("expected ptyExited=true after pane exits, got %+v", p.Facts(snap).Extra)
	}
	restartFx := p.Do(page.Command{Name: "restart"}, snap)
	if len(restartFx) != 1 {
		t.Fatalf("expected restart pane.spawn effect, got %#v", restartFx)
	}
	if r, ok := restartFx[0].(page.Run); !ok || r.Action != "pane.spawn" {
		t.Fatalf("expected page.Run pane.spawn on restart, got %#v", restartFx[0])
	}
}
