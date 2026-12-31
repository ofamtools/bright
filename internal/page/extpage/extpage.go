// Package extpage hosts Wave 4 pure-data extension pages (`pageKind: "extension"`)
// over JSON-RPC stdio and universal PTY tool fallback pages (`pageKind: "pane"`)
// with optional Unix-socket sideband state sync.
package extpage

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/extrpc"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
	"ofam.dev/o-tui/views"
)

const SettingEnabled, KindExtension, KindPane, defaultWindowLimit = "ui.extension_pages", "extension", "pane", 200

//go:embed view.json
var defaultViewJSON []byte

func HandlesKind(pageKind string) bool { return pageKind == KindExtension || pageKind == KindPane }

type (
	ClashItem         = keymap.ToolClash
	ToolActionRequest struct {
		Action string
		Args   map[string]any
	}
	// EndTools ends all tools, the idle ones too: Mabuchii itself ends.
	EndTools struct{}
)

// Page implements page.Page for `pageKind: "extension"` and `pageKind: "pane"`.
// Strictly encapsulated: zero exported fields and zero struct embedding.
type Page struct {
	pageID, pageKind, toolID, title, binary, command string
	args                                             []string
	host                                             *declarative.Host
	search                                           *searchbox.Box
	worker                                           *extrpc.Worker // makes the calls of the tool off the UI goroutine
	pool                                             *extrpc.Pool   // tools of pages that were left
	sideband                                         *extrpc.Sideband
	spec                                             extrpc.PageSpec
	result                                           extrpc.ReadResult
	rows, visible                                    []extrpc.Row
	windowOffset, windowLimit, totalRows             int
	asked                                            int    // offset of the newest read
	loading, reading, toTop                          bool   // no rows yet; a read is under way; its rows are for a new search
	refocus                                          string // row to stand on when the rows are there
	sortSpec, status, lastErr, ptyPaneID             string
	panX, panY, lastW, lastH                         int
	ptySpawned, ptyExited, left, greeted             bool
	wake                                             time.Time
	sockets                                          map[string]string // by page, so that a pane that is still running finds its socket again
	clashes                                          []ClashItem
	remapped                                         map[string]string
	pendingClash                                     *ClashItem
	snapVer                                          int64
}

func Spec() page.Spec {
	return page.Spec{
		New: func() page.Page {
			p := &Page{search: searchbox.New(), pool: extrpc.NewPool(), windowLimit: defaultWindowLimit, remapped: map[string]string{}, sockets: map[string]string{}}
			p.rebuildHost(defaultViewJSON, "")
			return p
		},
	}
}

func (p *Page) AttachClient(c *extrpc.Client, s page.Snapshot) []page.Effect {
	p.Close()
	p.worker, p.pageKind = extrpc.NewAttachedWorker(c, inline(s)), KindExtension
	return p.bootstrapRPC(s)
}
func (p *Page) AttachSideband(sb *extrpc.Sideband) {
	if p.sideband != nil {
		_ = p.sideband.Close()
	}
	p.sideband = sb
}
func (p *Page) Clashes() []ClashItem                { return slices.Clone(p.clashes) }
func (p *Page) Draw(c page.Canvas, s page.Snapshot) { p.host.Draw(c, s) }

// Close ends all tools, the idle ones too, and waits for them.
func (p *Page) Close() {
	if p.worker != nil {
		_ = p.worker.Close()
		p.worker = nil
	}
	p.pool.Close()
	p.AttachSideband(nil)
}

// leaveTool gives the tool back to the pool, which keeps it warm for a while.
func (p *Page) leaveTool(s page.Snapshot) {
	if p.worker != nil {
		p.pool.Put(p.worker, time.Duration(numberSetting(s, SettingIdleTTL, defaultIdleTTLSec))*time.Second)
		p.worker = nil
	}
	p.AttachSideband(nil)
}

// WakeAt is at once when a reply of the tool waits for Settle. Otherwise it is set once per frame, in
// Settle: a time counted from each call would never come.
func (p *Page) WakeAt() time.Time {
	if p.worker != nil {
		if at := p.worker.ReadyAt(); !at.IsZero() {
			return at
		}
	}
	return p.wake
}

func (p *Page) setWake() {
	if p.wake = (time.Time{}); p.pageKind == KindPane && p.sideband != nil && !p.ptyExited {
		p.wake = time.Now().Add(map[bool]time.Duration{true: 250 * time.Millisecond, false: time.Second}[p.sideband.State().Connected])
	}
}
func (p *Page) rebuildHost(viewRaw []byte, arrange string) {
	raw, arr := defaultViewJSON, presenter.NewList
	var rec views.ViewRecord
	if len(viewRaw) > 0 && json.Unmarshal(viewRaw, &rec) == nil {
		v := views.New()
		_ = v.RegisterSource(views.SourceSpec{Name: declarative.Rows}, func(views.SourceInput) value.Loaded[presenter.Dataset] {
			return value.Loaded[presenter.Dataset]{State: value.Ready}
		})
		if _, probs := v.Compile(rec); len(probs) == 0 {
			raw = viewRaw
		}
	}
	if a := map[string]declarative.Arrange{"table": presenter.NewTable, "outline": presenter.NewOutline}[arrange]; a != nil {
		arr = a
	}
	p.host = declarative.New(declarative.Spec{
		View: raw, Arrange: arr, Outline: presenter.OutlineRules{Closed: false}, Chrome: 4, Margin: true, Read: p.readDeclarative,
		Painters: map[string]declarative.Painter{"ext_canvas": p.paintExtCanvas, "pty_canvas": func(at declarative.Place) {
			if p.ptyPaneID != "" && at.Canvas.Terminal != nil {
				at.Canvas.Terminal(page.Terminal{Pane: p.ptyPaneID, Area: at.Rect, Focused: at.Canvas.Live})
			}
		}},
		Do: func(page.Intent, page.Snapshot) ([]page.Effect, bool) { return nil, false },
	})
}
func (p *Page) Facts(s page.Snapshot) page.Facts {
	f := p.host.Facts(s)
	f.Search, f.ModeFor, f.Badge, f.MinorModes = p.search.Facts(), "*", page.Badge{Text: map[bool]string{true: "PTY", false: "EXT"}[p.pageKind == KindPane], Color: "cyan"}, p.minorModes()
	f.Extra = map[string]string{"pageKind": p.pageKind, "toolId": p.toolName(), "pageId": p.pageID, "hasClashes": fmt.Sprint(len(p.clashes) > 0), "ptyExited": fmt.Sprint(p.ptyExited)}
	f.Guards = map[string]string{"pageKind": p.pageKind, "ptyExited": fmt.Sprint(p.ptyExited)}
	if row, ok := p.focusedRow(); ok {
		f.Focused, f.HasFocused = p.rowRecord(row, s), true
	} else if p.pageID != "" && s != nil {
		f.Focused, f.HasFocused = s.Record(domain.Ref{Kind: "page", ID: p.pageID})
	}
	return f
}
func (p *Page) Do(in page.Intent, s page.Snapshot) (fx []page.Effect) {
	switch in := in.(type) {
	case page.Show:
		p.refocus = ""
		fx = p.openPage(in.Record, s)
	case page.Leave:
		p.leaveTool(s)
		p.left, p.wake = p.pageID != "", time.Time{}
	case page.Settle:
		p.lastW, p.lastH = in.W, in.H
		if p.left && s != nil { // back on the screen by a way that shows no record
			if rec, ok := s.Record(domain.Ref{Kind: "page", ID: p.pageID}); ok {
				row, _ := p.focusedRow()
				p.refocus = row.ID
				fx = p.openPage(rec, s)
			}
		}
		fx = append(fx, p.collect(s)...) // before the host settles: a spec brings another view
		p.host.Do(in, s)
		p.syncPTYPane(s)
		p.setWake()
		if s != nil && page.Version(s) != p.snapVer {
			p.snapVer = page.Version(s)
			p.analyzeClashes(s)
		}
	case page.Search:
		if p.search.Do(in) || in.Op == "clear" || in.Paste != "" {
			p.refilter(s) // the rows that are here already, until the tool has answered
			p.host.Reset()
			p.host.Refresh(s)
			p.toTop = true
			p.fetchWindow(0, time.Duration(numberSetting(s, SettingSearchDebounce, defaultSearchDebounceMS))*time.Millisecond)
			fx = p.collect(s)
		}
	case page.Select:
		p.host.Do(in, s)
		p.toTop = false // the owner has moved on

		if p.pageKind == KindExtension && !p.reading && p.totalRows > len(p.rows) { // one window at a time
			if at := p.host.At(); at >= len(p.visible)-20 && p.windowOffset+len(p.rows) < p.totalRows {
				p.fetchWindow(min(p.totalRows-1, p.windowOffset+p.windowLimit/2), 0)
			} else if at < 10 && p.windowOffset > 0 {
				p.fetchWindow(max(0, p.windowOffset-p.windowLimit/2), 0)
			}
			fx = p.collect(s)
		}
	case page.Column:
		if p.pageKind == KindExtension && len(p.result.Canvases) > 0 {
			p.panX = max(0, p.panX+in.Step*4)
		} else if row, ok := p.focusedRow(); p.pageKind == KindExtension && ok {
			p.host.SetOpen(row.ID, in.Step > 0)
			p.host.Refresh(s)
		}
	case page.Update:
		if req, ok := in.Value.(ToolActionRequest); ok {
			fx = p.DoToolAction(req.Action, req.Args, s)
		} else if _, ok := in.Value.(EndTools); ok {
			p.Close()
		}
	case page.Command:
		fx = p.handleCommand(in, s)
	case page.Finished:
		if p.pageKind == KindPane && in.Action == "pane.spawn" {
			p.syncPTYPane(s)
			if in.Err != nil {
				p.lastErr, p.ptyExited = in.Err.Error(), true
			}
		}
	default:
		fx = p.host.Do(in, s)
	}
	if p.sideband != nil {
		st := p.sideband.State()
		if st.ToolID != "" && st.Connected && (!p.greeted || p.toolID != st.ToolID) {
			p.toolID = st.ToolID
			if p.hydrateRemaps(s); len(p.remapped) > 0 {
				_ = p.sideband.SendSync(extrpc.HostSyncMessage{Bindings: maps.Clone(p.remapped)})
			}
			p.analyzeClashes(s)
		}
		p.greeted = st.ToolID != "" && st.Connected
		p.title = cmp.Or(st.Title, p.title)
		fx = append(fx, translateEffects(p.sideband.DrainEffects())...)
	}
	return fx
}
func (p *Page) openPage(rec domain.Record, s page.Snapshot) []page.Effect {
	p.leaveTool(s)
	p.loading = false
	p.left, p.greeted, p.pendingClash, p.spec, p.result = false, false, nil, extrpc.PageSpec{}, extrpc.ReadResult{}
	p.pageID, p.pageKind = rec.ID, cmp.Or(strings.TrimSpace(rec.StringProp("pageKind")), KindExtension)
	p.title, p.binary, p.command, p.args = cmp.Or(strings.TrimSpace(rec.Title()), rec.ID), strings.TrimSpace(rec.StringProp("binary")), strings.TrimSpace(rec.StringProp("command")), domain.Strings(rec.Props["args"])
	p.toolID = strings.TrimPrefix(cmp.Or(strings.TrimSpace(rec.StringProp("extensionId")), domain.ExtensionNameFromBinary(cmp.Or(p.binary, rec.ID))), "ext-")
	p.windowOffset, p.totalRows, p.panX, p.panY, p.rows, p.visible, p.clashes = 0, 0, 0, 0, nil, nil, nil
	p.ptyPaneID, p.ptySpawned, p.ptyExited, p.lastErr, p.status = strings.TrimSpace(rec.StringProp("paneId")), false, false, "", ""
	p.search.Return("")
	p.rebuildHost(defaultViewJSON, "") // not the view of the tool before
	p.hydrateRemaps(s)
	if p.pageKind == KindPane {
		if s != nil && !s.PaneAlive(p.ptyPaneID) {
			p.ptyPaneID = "" // look for the one that this page started later
		}
		if p.syncPTYPane(s); p.ptyPaneID != "" && s != nil && s.PaneAlive(p.ptyPaneID) && p.sockets[p.pageID] != "" {
			p.sideband, _ = extrpc.ListenSideband(p.sockets[p.pageID])
		}
		return p.startPTYPage(s)
	}
	limits := page.OffLimits(s) // read here: the gate also runs off the UI goroutine
	w, err := p.pool.Take(context.Background(), p.pageID, extrpc.ClientConfig{Binary: p.binary, Args: p.args, Gate: func(_ context.Context, binary string, args []string) error {
		return limits.Check(domain.ProgramStart{Binary: binary, Args: args})
	}}, inline(s))
	if err != nil {
		p.host.Refresh(s)
		return p.fail("Extension start failed: " + err.Error())
	}
	p.worker = w
	return p.bootstrapRPC(s)
}
func (p *Page) startPTYPage(s page.Snapshot) []page.Effect {
	if p.sideband == nil {
		p.sideband, _ = extrpc.ListenSideband("")
	}
	p.ptyExited, p.ptySpawned = false, true
	p.analyzeClashes(s)
	if p.ptyPaneID != "" && s != nil && s.PaneAlive(p.ptyPaneID) {
		return nil
	}
	cmd := cmp.Or(strings.TrimSpace(p.command), strings.TrimSpace(strings.Join(append([]string{p.binary}, p.args...), " ")))
	if cmd == "" {
		p.ptyExited = true
		return p.fail("pane page requires command or binary")
	}
	env := map[string]any{}
	if p.sideband != nil {
		sp := p.sideband.State().SocketPath
		env["MAB_SIDEBAND"], env["MABUCHII_SIDEBAND"], p.sockets[p.pageID] = sp, sp, sp
	}
	p.ptyPaneID = "" // the new one is found when it has started
	return []page.Effect{page.Run{Action: "pane.spawn", Args: map[string]any{"harness": "shell", "title": cmp.Or(p.title, p.pageID), "command": cmd, "pageId": p.pageID, "env": env}}}
}
func (p *Page) syncPTYPane(s page.Snapshot) {
	if s == nil || p.pageKind != KindPane {
		return
	}
	if p.ptyPaneID != "" {
		p.ptyExited = p.ptySpawned && !s.PaneAlive(p.ptyPaneID)
		return
	}
	var newest domain.Record // after a restart the pane before can still be listed
	for r := range s.LivePanes() {
		saved, _ := s.Record(r.Ref()) // what runs does not know its page, only the record does
		if p.pageID != "" && cmp.Or(saved.StringProp("pageId"), r.StringProp("pageId")) == p.pageID && !r.CreatedAt.Before(newest.CreatedAt) {
			newest = r
		}
	}
	if newest.ID != "" {
		p.ptyPaneID, p.ptyExited = newest.ID, !s.PaneAlive(newest.ID)
	}
}
func (p *Page) handleCommand(in page.Command, s page.Snapshot) []page.Effect {
	switch in.Name {
	case "restart":
		if p.pageKind == KindPane {
			p.ptyPaneID = ""
			return p.startPTYPage(s)
		}
		if p.pageID != "" && s != nil {
			if rec, ok := s.Record(domain.Ref{Kind: "page", ID: p.pageID}); ok {
				if p.refocus = ""; p.worker != nil { // a fresh process, not a warm one
					p.worker.Drop()
					p.worker = nil
				}
				return p.openPage(rec, s)
			}
		}
	case "open":
		if row, ok := p.focusedRow(); ok {
			if ref := parseRef(row.Ref); !ref.IsZero() {
				return []page.Effect{page.Open{Ref: ref}}
			}
			return p.DoToolAction("open", nil, s)
		}
	case "attach":
		if p.ptyPaneID != "" {
			return []page.Effect{page.Attach{Pane: p.ptyPaneID}}
		}
	case "toggle_fold":
		if row, ok := p.focusedRow(); ok {
			p.host.SetOpen(row.ID, !p.host.Open(row.ID))
			p.host.Refresh(s)
		}
	case "sort":
		p.sortSpec = map[bool]string{true: "desc", false: "asc"}[p.sortSpec == "asc"]
		p.fetchWindow(p.asked, 0)
		return p.collect(s)
	case "remap_clash":
		if p.analyzeClashes(s); len(p.clashes) == 0 {
			return []page.Effect{page.Status{Text: "No keybinding clashes for " + p.toolMode()}}
		}
		c := p.clashes[0]
		p.pendingClash = &c
		return []page.Effect{page.Prompt{Title: fmt.Sprintf("Remap %q (%s)", c.Key, c.Action), Body: fmt.Sprintf("Clashes with %s in %s. Enter new key (live sync):", c.Conflicts, c.Mode), Hint: "Suggested: " + cmp.Or(c.Suggested, defaultRemapSuggestion), Initial: c.Suggested, Arg: "apply_remap"}}
	case "apply_remap":
		return p.applyRemap(in.Arg, s)
	case "tool_action":
		return p.DoToolAction(in.Arg, nil, s)
	}
	return nil
}
func (p *Page) DoToolAction(action string, args map[string]any, s page.Snapshot) []page.Effect {
	req := extrpc.ActionRequest{Action: action, Args: args}
	if row, ok := p.focusedRow(); ok {
		req.RowID = row.ID
	}
	if p.pageKind == KindPane {
		if p.sideband == nil {
			return p.fail("PTY sideband not connected")
		}
		if err := p.sideband.SendDo(req); err != nil {
			return p.fail("Sideband error: " + err.Error())
		}
		return nil
	}
	if p.worker == nil || !p.worker.Alive() {
		return p.fail("Extension process not running (press r to restart)")
	}
	p.worker.AskDo(req)
	return p.collect(s)
}
func translateEffects(specs []extrpc.EffectSpec) (out []page.Effect) {
	for _, e := range specs {
		switch strings.ToLower(strings.TrimSpace(e.Kind)) {
		case "open":
			if ref := parseRef(e.Ref); !ref.IsZero() {
				out = append(out, page.Open{Ref: ref})
			}
		case "run":
			if e.Action != "" {
				out = append(out, page.Run{Action: e.Action, Args: e.Args})
			}
		case "status":
			out = append(out, page.Status{Text: e.Text, IsErr: e.IsErr})
		case "copy":
			out = append(out, page.Copy{Text: e.Text, What: cmp.Or(e.What, "extension text")})
		case "pick":
			ch := make([]page.Choice, len(e.Choices))
			for i, c := range e.Choices {
				ch[i] = page.Choice{ID: c.ID, Label: c.Label, Detail: c.Detail, Badge: c.Badge, Color: c.Color}
			}
			out = append(out, page.Pick{Title: e.Title, Hint: e.Hint, Action: e.Action, Arg: e.Arg, Args: e.Args, Choices: ch})
		case "ask":
			if e.Action != "" {
				out = append(out, page.Ask{Action: e.Action, Args: e.Args})
			}
		}
	}
	return out
}

func (p *Page) toolMode() string { return "minor.tool." + p.toolName() }

// hydrateRemaps takes the keys that the owner gave to actions of this tool from the bindings.
func (p *Page) hydrateRemaps(s page.Snapshot) {
	p.remapped = keymap.ToolRemaps(p.toolMode(), storedBindings(s), p.toolBindings())
}
func storedBindings(s page.Snapshot) (out []keymap.Binding) {
	if s == nil {
		return nil
	}
	for _, r := range s.Find("binding", "") {
		if r.BoolProp("enabled") {
			out = append(out, keymap.Binding{ID: r.ID, Key: r.StringProp("key"), Mode: r.StringProp("mode"), Action: r.StringProp("action"), When: r.StringProp("when")})
		}
	}
	return out
}
func (p *Page) toolBindings() (out []keymap.Binding) {
	tbs := p.spec.Bindings
	if len(tbs) == 0 && p.sideband != nil {
		tbs = p.sideband.State().Bindings
	}
	for _, tb := range tbs {
		out = append(out, keymap.Binding{ID: tb.ID, Key: tb.Key, Mode: tb.Mode, Action: tb.Action, When: tb.When, Label: tb.Label})
	}
	return out
}
func (p *Page) analyzeClashes(s page.Snapshot) {
	p.clashes = keymap.AnalyzeToolClashes(p.toolMode(), storedBindings(s), p.toolBindings(), p.remapped)
}
func (p *Page) applyRemap(newKey string, s page.Snapshot) []page.Effect {
	if newKey = strings.TrimSpace(newKey); newKey == "" || p.pendingClash == nil {
		return []page.Effect{page.Status{Text: "Remap cancelled"}}
	}
	c := *p.pendingClash
	p.pendingClash, p.remapped[c.Action] = nil, newKey
	msg := extrpc.HostSyncMessage{Bindings: maps.Clone(p.remapped)}
	if p.worker != nil && p.worker.Alive() {
		p.worker.AskSync(msg)
	}
	if p.sideband != nil {
		_ = p.sideband.SendSync(msg)
	}
	p.analyzeClashes(s)
	bindID := "ext." + p.toolName() + "." + strings.ReplaceAll(c.Action, ".", "-")
	var persist page.Effect = page.Run{Action: "record.create", Args: map[string]any{"kind": "binding", "id": bindID, "props": map[string]any{"key": newKey, "mode": c.Mode, "action": c.Action, "enabled": true}}}
	if s != nil {
		for _, r := range s.Find("binding", "") { // the catalog of the tool may have given it another ID
			if r.ID == bindID || r.StringProp("mode") == c.Mode && r.StringProp("action") == c.Action {
				persist = page.Patch{Ref: r.Ref(), Props: map[string]any{"key": newKey, "enabled": true}}
			}
		}
	}
	return []page.Effect{persist, page.Status{Text: fmt.Sprintf("Remapped %s: %s -> %s (synced live)", c.Action, c.Key, newKey)}}
}
func (p *Page) refilter(s page.Snapshot) {
	matcher := p.search.Matcher(s, "*")
	if matcher.IsEmpty() {
		p.visible = p.rows
	} else {
		p.visible = slices.DeleteFunc(slices.Clone(p.rows), func(r extrpc.Row) bool {
			_, ok := matcher.MatchFields(r.Title, r.ID, r.Title+" "+r.ID+" "+strings.Join(r.Badges, " "))
			return !ok
		})
	}
}
func (p *Page) readDeclarative(s page.Snapshot) declarative.Reading {
	if p.pageID == "" && p.worker == nil && p.sideband == nil {
		return declarative.Reading{Values: func() []value.Field { return []value.Field{declarative.Flag("missing", true)} }}
	}
	byID, lines := make(map[string]int, len(p.visible)), make([]declarative.Line, len(p.visible))
	for i, r := range p.visible {
		byID[r.ID] = i + 1
	}
	for i, r := range p.visible {
		row := r
		lines[i] = declarative.Line{Key: cmp.Or(row.ID, fmt.Sprintf("row-%d", i)), Under: byID[row.ParentID], Record: p.rowRecord(row, s), Values: func() []value.Field {
			return []value.Field{declarative.Text("title", row.Title), declarative.Text("badges", strings.Join(row.Badges, " · "))}
		}}
	}
	return declarative.Reading{Lines: lines, Values: func() []value.Field {
		remapKey := page.CommandKey(s, "extension_page", "remap_clash", 0, "R")
		restartKey := page.CommandKey(s, "extension_page", "restart", 0, "r")
		clash, win := "", ""
		if len(p.clashes) > 0 {
			clash = page.JoinHints(fmt.Sprintf("⚠ %d clash", len(p.clashes)), page.Hint("remap", remapKey))
		}
		if p.totalRows > 0 {
			win = fmt.Sprintf("%d–%d / %d", p.windowOffset+1, p.windowOffset+len(p.visible), p.totalRows)
		}
		defaultFooter := page.JoinHints(
			page.Hint("move", page.MotionKey(s, "line", 1, "j"), page.MotionKey(s, "line", -1, "k")),
			page.Hint("search", page.ActionKey(s, "ui.search.open", "/")),
			page.Hint("fold", page.CommandKey(s, "extension_page", "toggle_fold", 0, "space")),
			page.Hint("remap", remapKey),
			page.Hint("restart", restartKey),
		)
		if p.pageKind == KindPane {
			defaultFooter = page.JoinHints(
				page.Hint("type in the tool", "enter"),
				page.Hint("remap", remapKey),
				page.Hint("restart", restartKey),
			)
		}
		return []value.Field{
			declarative.Text("badge", map[bool]string{true: "PTY", false: "EXT"}[p.pageKind == KindPane]), declarative.Text("mode", p.result.Mode), declarative.Text("clashBadge", clash),
			declarative.Text("title", cmp.Or(p.result.Header, p.title, p.pageID)), declarative.Text("subtitle", p.toolMode()),
			declarative.Flag("isPane", p.pageKind == KindPane), declarative.Flag("ptyExited", p.ptyExited), declarative.Flag("loading", p.loading), declarative.Text("exitTitle", cmp.Or(p.title, "Tool")+" exited"),
			declarative.Flag("hasCanvas", len(p.result.Canvases) > 0), declarative.Text("footer", cmp.Or(p.lastErr, p.result.Footer, p.status, defaultFooter)), declarative.Text("window", win),
		}
	}}
}

const defaultRemapSuggestion = "alt+x"

func (p *Page) paintExtCanvas(at declarative.Place) {
	fid := ""
	if row, ok := p.focusedRow(); ok {
		fid = row.ID
	}
	for _, name := range append(slices.Clone(p.spec.Canvases), slices.Sorted(maps.Keys(p.result.Canvases))...) {
		if ops, ok := p.result.Canvases[name]; ok {
			extrpc.PaintCanvasOps(at.Canvas.Screen, at.Rect, ops, at.Canvas.Palette, at.Back, p.panX, p.panY, fid)
			return
		}
	}
}
func (p *Page) focusedRow() (extrpc.Row, bool) {
	if p.pageKind == KindPane && p.sideband != nil && p.sideband.State().Row != nil {
		return *p.sideband.State().Row, true
	}
	if i, ok := p.host.Current(); ok && i >= 0 && i < len(p.visible) {
		return p.visible[i], true
	}
	return extrpc.Row{}, false
}
func (p *Page) rowRecord(row extrpc.Row, s page.Snapshot) domain.Record {
	if ref := parseRef(row.Ref); !ref.IsZero() && s != nil {
		if rec, ok := s.Record(ref); ok {
			return rec
		}
	}
	props := maps.Clone(row.Props)
	if props == nil {
		props = map[string]any{}
	}
	if _, ok := props["title"]; !ok && row.Title != "" {
		props["title"] = row.Title
	}
	if len(row.Badges) > 0 {
		props["badges"] = slices.Clone(row.Badges)
	}
	props["extensionId"] = p.toolName()
	return domain.Record{Kind: cmp.Or(strings.TrimSpace(row.Kind), "ext_item"), ID: cmp.Or(strings.TrimSpace(row.ID), p.pageID), Props: props}
}
func (p *Page) minorModes() []string {
	out := []string{p.toolMode()}
	add := func(ms []string) {
		for _, m := range ms {
			if m != "" && !slices.Contains(out, m) {
				out = append(out, m)
			}
		}
	}
	if p.result.Facts != nil {
		add(p.result.Facts.MinorModes)
	}
	if p.sideband != nil && p.sideband.State().Facts != nil {
		add(p.sideband.State().Facts.MinorModes)
	}
	return out
}
func (p *Page) toolName() string {
	return cmp.Or(strings.TrimSpace(p.toolID), strings.TrimSpace(p.spec.ID), strings.TrimSpace(p.pageID), "extension")
}
func (p *Page) fail(msg string) []page.Effect {
	p.lastErr = msg
	return []page.Effect{page.Status{Text: msg, IsErr: true}}
}
func parseRef(raw string) domain.Ref {
	if k, id, ok := strings.Cut(strings.TrimSpace(raw), ":"); ok && strings.TrimSpace(k) != "" && strings.TrimSpace(id) != "" {
		return domain.Ref{Kind: strings.TrimSpace(k), ID: strings.TrimSpace(id)}
	}
	return domain.Ref{}
}
