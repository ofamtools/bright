// Package feed is the Feed page and its expanded card modal: multi-facet turn filters,
// stacked and 4-column card layouts, per-pane turn paging, captured signals view, and the
// prompt composer.
package feed

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/composer"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/o-tui/presenter"
)

//go:embed view.json
var viewRaw []byte

var viewParts = func() map[string]json.RawMessage {
	var parts map[string]json.RawMessage
	if err := json.Unmarshal(viewRaw, &parts); err != nil {
		panic("feed view.json: " + err.Error())
	}
	return parts
}()

const (
	viewSummary        = 0
	viewTurns          = 1
	viewPTY            = 2
	collapsedViewCount = 2 // Collapsed inline cards: Summary (1/2) & Turns (2/2) only.
	expandedViewCount  = 3 // Expanded card modal: Summary (1/3), Turns (2/3), Live PTY (3/3).

	gutterWidth = 6
)

// Page holds all private Feed page state.
type Page struct {
	request                        feedRequest
	pending                        <-chan *Page
	previews                       page.Previews[previewKey, *cardLayout]
	reading                        declarative.Reading
	openQuestions                  int
	target                         domain.Record
	resume                         *kept
	host                           *declarative.Host
	signalsHost                    *declarative.Host
	turnsHost                      *declarative.Host
	composer                       *composer.Box
	cursor                         int
	scroll                         int
	viewBottom                     int
	lastW                          int
	lastH                          int
	composing                      bool
	expanded                       map[string]bool
	cardViews                      map[string]int // 0=answer, 1=turns
	cardScroll                     map[string]int
	paneTurnIdx                    map[string]int // per-pane turn page offset (0 = newest)
	signalKey                      string
	cachedSignals                  []domain.Record
	layoutReads                    page.EveryNounBut
	layoutSettings, signalSettings page.SettingsRead
	layoutLook                     string // the settings that the layouts were made with
	layoutVersion                  int64
	layoutTurns                    int64
	layouts                        map[string]*cardLayout
	groups                         *turnGroups // the listed turns by pane, kept while nothing changes
	sigData                        []domain.Record
	unreadOnly                     bool
	starredOnly                    bool
	activeOnly                     bool
	liveOnly                       bool
	liveInit                       bool
	taskOnly                       bool
	signalsView                    bool
	shown                          domain.Ref // the pane or turn that enter went to: listed whatever the filter
	lastCycleLabel                 string
	lastToggleState                bool
	colFocus                       int
	extraIdx                       int
	promotedChild                  map[string]string
	pendingSideSpawnParent         string
}

// Specs returns the Feed page and its expanded card modal, sharing one Page and composer.
func Specs(comp *composer.Box) (full, modal page.Spec) {
	if comp == nil {
		comp = composer.New()
	}
	p := &Page{
		composer:      comp,
		expanded:      map[string]bool{},
		cardViews:     map[string]int{},
		cardScroll:    map[string]int{},
		paneTurnIdx:   map[string]int{},
		groups:        &turnGroups{},
		promotedChild: map[string]string{},
	}
	p.initHosts()
	full = page.Spec{
		New:  func() page.Page { return p },
		Keys: feedKeys(),
	}
	modal = page.Spec{
		New:  func() page.Page { return newCard(p) },
		Keys: cardKeys(),
	}
	return full, modal
}

func (p *Page) initHosts() {
	noop := func(page.Intent, page.Snapshot) ([]page.Effect, bool) { return nil, false }
	p.host = declarative.New(declarative.Spec{
		View: viewParts["page"], Arrange: presenter.NewList, MinW: 30, MinH: 12,
		Read: p.readPage, Do: noop,
		Painters: map[string]declarative.Painter{"body": p.paintBody},
	})
	p.signalsHost = declarative.New(declarative.Spec{
		View: viewParts["signals"], Arrange: presenter.NewList, Chrome: 3, Margin: true,
		Stamp: p.signalStamp, Read: p.readSignals, Do: noop,
		Painters: map[string]declarative.Painter{"sig_hit": p.paintSignalHit},
	})
	p.turnsHost = declarative.New(declarative.Spec{
		View: viewParts["turns"], Arrange: presenter.NewList,
		Read: p.readTurns, Do: noop,
		Painters: map[string]declarative.Painter{"cards": p.paintCards},
	})
}

// Intent constructors used by the shell for catalog actions and cross-page navigation.
func Filter(name string) page.Command { return page.Command{Name: "filter:" + name} }
func CycleView() page.Command         { return page.Command{Name: "cycle_view"} }
func CycleCardView(r domain.Record) page.Command {
	return page.Command{Name: "cycle_key:" + cardViewKey(r)}
}
func ExpandAll() page.Command                  { return page.Command{Name: "expand_all"} }
func ResetAfterSubmit() page.Command           { return page.Command{Name: "reset_after_submit"} }
func ResetPaneTurn(paneID string) page.Command { return page.Command{Name: "reset_turn:" + paneID} }
func SetPaneTurn(paneID string, off int) page.Command {
	return page.Command{Name: "set_turn:" + paneID, N: off}
}
func FocusPane(paneID string) page.Command { return page.Command{Name: "focus_pane:" + paneID} }
func Zoom() page.Command                   { return page.Command{Name: "zoom"} }
func CloseModal() page.Command             { return page.Command{Name: "close"} }
func UpdateModalTurn(id string) page.Command {
	return page.Command{Name: "update_turn:" + id}
}

func feedKeys() []page.Key {
	keys := []page.Key{
		// Side-terminal interactive controls (guarded so primary card & composer keys stay untouched).
		{Name: "enter", Mode: "normal", When: "sideFocused", EndsCount: true, Intent: page.Command{Name: "side_attach"}},
		{Name: "i", Mode: "normal", When: "sideFocused", EndsCount: true, Intent: page.Command{Name: "side_attach"}},
		{Name: "a", Mode: "normal", When: "sideFocused", EndsCount: true, Intent: page.Command{Name: "side_attach"}},
		{Name: "alt+l", Mode: "normal", When: "sideFocusEnabled", EndsCount: true, Intent: page.Command{Name: "side_focus", N: 1}},
		{Name: "alt+right", Mode: "normal", When: "sideFocusEnabled", EndsCount: true, Intent: page.Command{Name: "side_focus", N: 1}},
		{Name: "ctrl+right", Mode: "normal", When: "sideFocusEnabled", EndsCount: true, Intent: page.Command{Name: "side_focus", N: 1}},
		{Name: "ctrl+l", Mode: "normal", When: "sideFocusEnabled", EndsCount: true, Intent: page.Command{Name: "side_focus", N: 1}},
		{Name: "alt+h", Mode: "normal", When: "sideFocusEnabled", EndsCount: true, Intent: page.Command{Name: "side_focus", N: -1}},
		{Name: "alt+left", Mode: "normal", When: "sideFocusEnabled", EndsCount: true, Intent: page.Command{Name: "side_focus", N: -1}},
		{Name: "ctrl+left", Mode: "normal", When: "sideFocusEnabled", EndsCount: true, Intent: page.Command{Name: "side_focus", N: -1}},
		{Name: "backtab", Mode: "normal", When: "sideFocusEnabled", EndsCount: true, Intent: page.Command{Name: "side_focus_cycle"}},
		{Name: "P", Mode: "normal", When: "sideFocusEnabled", EndsCount: true, Intent: page.Command{Name: "side_promote"}},
		{Name: ">", Mode: "normal", When: "sideFocusEnabled", EndsCount: true, Intent: page.Command{Name: "side_cycle_child", N: 1}},
		{Name: "<", Mode: "normal", When: "sideFocusEnabled", EndsCount: true, Intent: page.Command{Name: "side_cycle_child", N: -1}},
		{Name: "s", Mode: "normal", When: "signals!=true", EndsCount: true, Intent: page.Command{Name: "side_spawn"}},

		// Normal-mode composer Vim motions (keep `e` free for record.set).
		{Name: "i", Mode: "normal", When: "!sideFocused", EndsCount: true, Intent: page.Command{Name: "vim:i"}},
		{Name: "a", Mode: "normal", When: "!sideFocused", EndsCount: true, Intent: page.Command{Name: "vim:a"}},
		{Name: "A", Mode: "normal", When: "!sideFocused", EndsCount: true, Intent: page.Command{Name: "vim:A"}},
		{Name: "C", Mode: "normal", When: "!sideFocused", EndsCount: true, Intent: page.Command{Name: "vim:C"}},
		{Name: "D", Mode: "normal", When: "hasText && signals!=true", EndsCount: true, Intent: page.Command{Name: "vim:D"}},
		{Name: "x", Mode: "normal", When: "hasText && signals!=true", EndsCount: true, Intent: page.Command{Name: "vim:x"}},
		{Name: "w", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "vim:w"}},
		{Name: "b", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "vim:b"}},
		{Name: "u", Mode: "normal", When: "canUndo", EndsCount: true, Intent: page.Command{Name: "vim:u"}},
		{Name: "0", Mode: "normal", When: "!counting && hasText && signals!=true", EndsCount: true, Intent: page.Command{Name: "vim_move:0"}},
		{Name: "^", Mode: "normal", When: "hasText && signals!=true", EndsCount: true, Intent: page.Command{Name: "vim_move:^"}},
		{Name: "$", Mode: "normal", When: "hasText && signals!=true", EndsCount: true, Intent: page.Command{Name: "vim_move:$"}},
		{Name: "tab", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "pick_task"}},
		{Name: "enter", Mode: "normal", When: "!sideFocused", EndsCount: true, Intent: page.Command{Name: "expand"}},

		// Insert-mode prompt composer controls.
		{Name: "esc", Mode: "insert", Intent: page.Command{Name: "leave"}},
		{Name: "enter", Mode: "insert", When: "pasting", Intent: page.Command{Name: "paste_newline"}},
		{Name: "enter", Mode: "insert", When: "!pasting", Intent: page.Command{Name: "submit"}},
		{Name: "ctrl+s", Mode: "insert", Intent: page.Command{Name: "submit"}},
	}
	return keys
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	at, textLen := p.composer.Caret()
	extra := map[string]string{
		"liveOnly":  strconv.FormatBool(p.isLiveOnly(s)),
		"unread":    strconv.FormatBool(p.unreadOnly),
		"starred":   strconv.FormatBool(p.starredOnly),
		"active":    strconv.FormatBool(p.activeOnly),
		"taskOnly":  strconv.FormatBool(p.taskOnly),
		"signals":   strconv.FormatBool(p.signalsView),
		"lastLabel": p.lastCycleLabel,
	}
	if p.composer.Len() > 0 {
		extra["hasText"] = "true"
	}
	if p.composer.CanUndo() {
		extra["canUndo"] = "true"
	}
	if p.signalsView {
		sc := p.signalsHost.Facts(s).Cursor
		sigs := p.signalRecords(s)
		p.sigData = sigs
		cur := clamp(p.cursor, len(sigs))
		f := page.Facts{
			Cursor: page.Cursor{
				At: cur, Size: len(sigs), Chrome: 12, RowHeight: 1,
				ViewTop: sc.ViewTop, ViewBottom: sc.ViewBottom, HasViewport: true, InHistory: true,
			},
			Editing: p.composing, Caret: at, TextLen: textLen, EditText: p.composer.Text(),
			Extra: extra,
		}
		if len(sigs) > 0 {
			f.Focused, f.HasFocused = sigs[cur], true
		}
		return f
	}
	turns := p.filteredTurns(s)
	cur := clamp(p.cursor, len(turns))
	vt, vb := 0, 0
	if len(turns) > 0 {
		vt = clamp(p.scroll, len(turns))
		vb = clamp(p.viewBottom, len(turns))
		if p.lastH == 0 {
			vb = len(turns) - 1
		}
		if vb < vt {
			vb = vt
		}
	}
	f := page.Facts{
		Cursor: page.Cursor{
			At: cur, Size: len(turns), Chrome: 10, RowHeight: 5,
			ViewTop: vt, ViewBottom: vb, HasViewport: true, InHistory: true,
		},
		Editing: p.composing, Caret: at, TextLen: textLen, EditText: p.composer.Text(),
		Insets:  true,
		ModeFor: "*",
		Extra:   extra,
	}
	if p.sideFocusEnabled(s) {
		extra["sideFocusEnabled"] = "true"
	}
	if len(turns) > 0 {
		tr := turns[cur]
		extra["view"] = strconv.Itoa(p.cardViewMode(tr, s))
		extra["viewCount"] = strconv.Itoa(p.cardViewCount(tr, s))
		if p.expanded[tr.ID] {
			extra["expanded"] = "true"
		}
		effCol, effExtraIdx, sideTarget := p.effectiveSideFocus(tr, s)
		extra["sideFocus"] = sideFocusLabel(effCol)
		if sideTarget != nil {
			f.Focused, f.HasFocused = *sideTarget, true
			extra["sideFocused"] = "true"
			extra["sidePane"] = sideTarget.ID
			if effCol == colExtra {
				extra["sideExtraIdx"] = strconv.Itoa(effExtraIdx)
			}
		} else {
			f.Focused, f.HasFocused = tr, true
			f.View = p.cardView(tr, s)
		}
	}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Command:
		return p.command(in, s)
	case page.Select:
		p.shown = domain.Ref{}
		p.selectRow(in.Index, s)
	case page.Reveal:
		p.reveal(in.Record, s)
	case page.Column:
		return p.column(in.Step, s)
	case page.Window:
		if in.Vertical {
			return nil
		}
		return p.moveSideFocus(in.Step, s)
	case page.Click:
		return p.click(in, s)
	case page.Wheel:
		if in.Delta != 0 {
			step := 1
			if in.Delta < 0 {
				step = -1
			}
			p.selectRow(p.cursor+step, s)
		}
	case page.Show:
		p.show(in.Record, s)
	case page.Type:
		p.composer.Type(in.Rune)
		return []page.Effect{page.SaveDraft{}}
	case page.Edit:
		if p.composer.Edit(in.Op) {
			return []page.Effect{page.SaveDraft{}}
		}
	case page.ReplaceText:
		p.composer.ReplaceBeforeCaret(in.Back, in.Text)
		return []page.Effect{page.SaveDraft{}}
	case page.Settle:
		p.refreshProjection(s)
		p.settle(in, s)
	case page.Finished:
		p.handleSideSpawnFinished(in, s)
	}
	return nil
}

func (p *Page) exitComposer() []page.Effect {
	if !p.composing {
		return nil
	}
	p.composing = false
	p.composer.ClampNormal()
	return []page.Effect{page.Mode{Insert: false}, page.SaveDraft{}}
}

func (p *Page) click(in page.Click, s page.Snapshot) []page.Effect {
	switch in.Kind {
	case "composer":
		p.composing = true
		p.resetSideFocus()
		return []page.Effect{page.Mode{Insert: true}}

	case "card":
		out := p.exitComposer()
		p.selectRow(in.Index, s)
		p.resetSideFocus()
		return out

	case "side_card":
		out := p.exitComposer()
		if p.signalsView {
			p.selectRow(in.Index, s)
			return out
		}
		turns := p.filteredTurns(s)
		if len(turns) == 0 {
			return out
		}
		p.cursor = clamp(in.Index, len(turns))
		tr := turns[p.cursor]
		if p.sideFocusEnabled(s) {
			primaryShell, extraPanes := p.childPanes(cardPaneID(tr), s)
			switch {
			case primaryShell != nil && (in.ID == primaryShell.ID || in.Sub < 0):
				p.colFocus = colShell
				p.extraIdx = 0
			case len(extraPanes) > 0:
				ei := -1
				if in.ID != "" {
					ei = slices.IndexFunc(extraPanes, func(r domain.Record) bool { return r.ID == in.ID })
				}
				if ei < 0 && in.Sub >= 0 {
					ei = clamp(in.Sub, len(extraPanes))
				}
				if ei >= 0 {
					p.colFocus = colExtra
					p.extraIdx = ei
				} else if primaryShell != nil {
					p.colFocus = colShell
					p.extraIdx = 0
				} else {
					p.resetSideFocus()
				}
			default:
				p.resetSideFocus()
			}
		} else {
			p.resetSideFocus()
		}
		if p.lastW >= 30 && p.lastH >= 12 {
			p.settle(page.Settle{W: p.lastW, H: p.lastH}, s)
		}
		return out

	case "term":
		out := p.exitComposer()
		if in.ID == "" || p.signalsView {
			return out
		}
		turns := p.filteredTurns(s)
		for i, tr := range turns {
			if cardPaneID(tr) == in.ID {
				p.cursor = i
				p.resetSideFocus()
				if p.lastW >= 30 && p.lastH >= 12 {
					p.settle(page.Settle{W: p.lastW, H: p.lastH}, s)
				}
				return out
			}
		}
		for i, tr := range turns {
			primaryShell, extraPanes := p.childPanes(cardPaneID(tr), s)
			if primaryShell != nil && primaryShell.ID == in.ID {
				p.cursor = i
				if p.sideFocusEnabled(s) {
					p.colFocus = colShell
					p.extraIdx = 0
				} else {
					p.resetSideFocus()
				}
				if p.lastW >= 30 && p.lastH >= 12 {
					p.settle(page.Settle{W: p.lastW, H: p.lastH}, s)
				}
				return out
			}
			if ei := slices.IndexFunc(extraPanes, func(r domain.Record) bool { return r.ID == in.ID }); ei >= 0 {
				p.cursor = i
				if p.sideFocusEnabled(s) {
					p.colFocus = colExtra
					p.extraIdx = ei
				} else {
					p.resetSideFocus()
				}
				if p.lastW >= 30 && p.lastH >= 12 {
					p.settle(page.Settle{W: p.lastW, H: p.lastH}, s)
				}
				return out
			}
		}
		return out
	}
	return nil
}

func (p *Page) selectRow(idx int, s page.Snapshot) {
	p.target = domain.Record{}
	prev := p.cursor
	if p.signalsView {
		sigs := p.signalRecords(s)
		p.cursor = clamp(idx, len(sigs))
		p.signalsHost.Do(page.Select{Index: p.cursor}, s)
	} else {
		p.cursor = clamp(idx, len(p.filteredTurns(s)))
	}
	if p.cursor != prev {
		p.resetSideFocus()
	}
	if p.lastW >= 30 && p.lastH >= 12 {
		p.settle(page.Settle{W: p.lastW, H: p.lastH}, s)
	}
}

func (p *Page) show(rec domain.Record, s page.Snapshot) {
	if _, ok := page.Background(s); ok {
		p.target = rec
	}
	if p.signalsView {
		return
	}
	turns := p.filteredTurns(s)
	if i := slices.IndexFunc(turns, func(t domain.Record) bool { return t.Ref() == rec.Ref() }); i >= 0 {
		if i != p.cursor {
			p.resetSideFocus()
		}
		p.cursor = i
	}
}

func (p *Page) column(step int, s page.Snapshot) []page.Effect {
	if p.signalsView {
		return nil
	}
	turns := p.filteredTurns(s)
	if len(turns) == 0 {
		if p.composer.Len() > 0 {
			key := "right"
			if step < 0 {
				key = "left"
			}
			p.composer.VimMotion(key, max(step, -step))
		}
		return nil
	}
	rec := turns[clamp(p.cursor, len(turns))]
	if effCol, _, _ := p.effectiveSideFocus(rec, s); effCol != colPrimary {
		return p.moveSideFocus(step, s)
	}
	if p.composer.Len() > 0 {
		key := "right"
		if step < 0 {
			key = "left"
		}
		p.composer.VimMotion(key, max(step, -step))
		return nil
	}
	if rec.Kind == "turn" {
		if _, status, ok := p.pageTurn(rec, step, nil, s); ok {
			return []page.Effect{page.Status{Text: status}}
		}
	}
	return nil
}

func (p *Page) command(c page.Command, s page.Snapshot) []page.Effect {
	switch {
	case strings.HasPrefix(c.Name, "vim:"):
		key := strings.TrimPrefix(c.Name, "vim:")
		cnt := max(1, c.N)
		consumed, enterIns := p.composer.VimMotion(key, cnt)
		if !consumed {
			return nil
		}
		var out []page.Effect
		if enterIns {
			p.composing = true
			out = append(out, page.Mode{Insert: true})
		}
		out = append(out, page.SaveDraft{})
		return out
	case strings.HasPrefix(c.Name, "vim_move:"):
		key := strings.TrimPrefix(c.Name, "vim_move:")
		p.composer.VimMotion(key, max(1, c.N))
		return nil
	case strings.HasPrefix(c.Name, "filter:"):
		p.applyFilter(strings.TrimPrefix(c.Name, "filter:"), s)
		return nil
	case strings.HasPrefix(c.Name, "cycle_key:"):
		key := strings.TrimPrefix(c.Name, "cycle_key:")
		next, count := p.cycleKeyViewFor(key, s)
		p.lastCycleLabel = collapsedViewLabelCount(next, count)
		return nil
	case strings.HasPrefix(c.Name, "reset_turn:"):
		pid := strings.TrimPrefix(c.Name, "reset_turn:")
		delete(p.paneTurnIdx, pid)
		return nil
	case strings.HasPrefix(c.Name, "set_turn:"):
		pid := strings.TrimPrefix(c.Name, "set_turn:")
		p.paneTurnIdx[pid] = c.N
		return nil
	case strings.HasPrefix(c.Name, "focus_pane:"):
		p.focusPane(strings.TrimPrefix(c.Name, "focus_pane:"), s)
		return nil
	}

	switch c.Name {
	case "side_focus":
		return p.moveSideFocus(c.N, s)
	case "side_focus_cycle":
		return p.cycleSideFocus(s)
	case "side_attach":
		return p.attachSidePane(s)
	case "side_promote":
		return p.promoteSidePane(s)
	case "side_cycle_child":
		return p.cycleSideChild(c.N, s)
	case "side_spawn":
		return p.spawnSideShell(s)
	case "pick_task":
		return []page.Effect{page.PickTask{}}
	case "expand":
		if p.signalsView {
			return nil
		}
		if f := p.Facts(s); f.HasFocused {
			return []page.Effect{page.OpenModal{Kind: "card", Record: f.Focused}}
		}
	case "compose":
		p.composing = true
		return []page.Effect{page.Mode{Insert: true}}
	case "leave":
		p.composing = false
		p.composer.ClampNormal()
		return []page.Effect{page.Mode{Insert: false}, page.SaveDraft{}}
	case "newline":
		p.composer.Insert("\n")
		return []page.Effect{page.SaveDraft{}}
	case "paste_newline":
		p.composer.Insert("\n")
		return nil
	case "submit":
		p.composing = false
		return []page.Effect{page.SubmitPrompt{}, page.Mode{Insert: false}}
	case "reset_after_submit":
		p.cursor = 0
		p.scroll = 0
		p.signalsView = false
		p.resetSideFocus()
	case "cycle_view":
		f := p.Facts(s)
		if f.HasFocused {
			next, count := p.cycleCardView(f.Focused, s)
			p.lastCycleLabel = collapsedViewLabelCount(next, count)
		}
	case "expand_all":
		return p.toggleExpandAll(s)
	}
	return nil
}

func (p *Page) applyFilter(name string, s page.Snapshot) {
	wasSignals := p.signalsView
	p.target = domain.Record{}
	switch name {
	case "signals":
		p.signalsView = !p.signalsView
		p.lastToggleState = p.signalsView
	case "unread":
		p.unreadOnly = !p.unreadOnly
		p.lastToggleState = p.unreadOnly
	case "starred":
		p.starredOnly = !p.starredOnly
		p.lastToggleState = p.starredOnly
	case "active":
		p.activeOnly = !p.activeOnly
		p.lastToggleState = p.activeOnly
	case "live":
		p.liveOnly = !p.isLiveOnly(s)
		p.liveInit = true
		p.lastToggleState = p.liveOnly
	case "task":
		p.taskOnly = !p.taskOnly
		p.lastToggleState = p.taskOnly
	case "reset":
		p.unreadOnly = false
		p.starredOnly = false
		p.activeOnly = false
		p.liveOnly = false
		p.liveInit = true
		p.taskOnly = false
		p.signalsView = false
	}
	if p.signalsView != wasSignals {
		p.cursor, p.scroll, p.viewBottom = 0, 0, 0
	}
	p.resetSideFocus()
	if p.lastW >= 30 && p.lastH >= 12 {
		p.settle(page.Settle{W: p.lastW, H: p.lastH}, s)
	}
}

func (p *Page) focusPane(paneID string, s page.Snapshot) {
	if _, ok := page.Background(s); ok {
		p.target = domain.Record{Kind: "pane", ID: paneID}
	}
	p.signalsView = false
	p.unreadOnly = false
	p.starredOnly = false
	p.activeOnly = false
	p.liveOnly = false
	p.liveInit = true
	p.taskOnly = false
	p.resetSideFocus()
	turns := p.filteredTurns(s)
	for i, tr := range turns {
		if tr.StringProp("paneId") == paneID {
			p.cursor = i
			return
		}
	}
	p.cursor = 0
	p.scroll = 0
	p.viewBottom = 0
	if p.lastW >= 30 && p.lastH >= 12 {
		p.settle(page.Settle{W: p.lastW, H: p.lastH}, s)
	}
}

func (p *Page) toggleExpandAll(s page.Snapshot) []page.Effect {
	turns := p.filteredTurns(s)
	anyCollapsed := false
	for _, tr := range turns {
		if !p.expanded[tr.ID] {
			anyCollapsed = true
			break
		}
	}
	for _, tr := range turns {
		p.expanded[tr.ID] = anyCollapsed
	}
	if anyCollapsed {
		return []page.Effect{page.Status{Text: "Expanded all Feed cards"}}
	}
	return []page.Effect{page.Status{Text: "Collapsed all Feed cards"}}
}

// Helper methods shared with Card modal (never access Page fields directly from Card).

func (p *Page) isLiveOnly(s page.Snapshot) bool {
	if p.liveInit {
		return p.liveOnly
	}
	return s.Flag("feed.hide_exited_panes", false)
}

func (p *Page) cardViewCount(rec domain.Record, s page.Snapshot) int {
	if isClosedPane(rec, s) {
		return 1
	}
	return collapsedViewCount
}

func (p *Page) cardViewMode(rec domain.Record, s page.Snapshot) int {
	if p.cardViewCount(rec, s) <= 1 {
		return viewSummary
	}
	v := p.cardViews[cardViewKey(rec)]
	if v < 0 || v >= collapsedViewCount {
		return viewSummary
	}
	return v
}

func (p *Page) cycleKeyView(key string) int {
	v := p.cardViews[key]
	if v < 0 || v >= collapsedViewCount {
		v = viewSummary
	}
	next := (v + 1) % collapsedViewCount
	p.cardViews[key] = next
	p.cardScroll[key] = 0
	return next
}

func (p *Page) cycleCardView(rec domain.Record, s page.Snapshot) (int, int) {
	key := cardViewKey(rec)
	count := p.cardViewCount(rec, s)
	if count <= 1 {
		p.cardViews[key] = viewSummary
		p.cardScroll[key] = 0
		return viewSummary, 1
	}
	return p.cycleKeyView(key), count
}

func (p *Page) cycleKeyViewFor(key string, s page.Snapshot) (int, int) {
	if kind, id, ok := strings.Cut(key, ":"); ok && id != "" && s != nil {
		if rec, found := s.Record(domain.Ref{Kind: kind, ID: id}); found {
			return p.cycleCardView(rec, s)
		}
		if kind == "pane" {
			return p.cycleCardView(domain.Record{Kind: "pane", ID: id}, s)
		}
	}
	return p.cycleKeyView(key), collapsedViewCount
}

func (p *Page) setExpanded(id string, on bool) {
	if id == "" {
		return
	}
	if on {
		p.expanded[id] = true
	} else {
		delete(p.expanded, id)
	}
}

func (p *Page) pageTurn(rec domain.Record, delta int, turns []domain.Record, s page.Snapshot) (domain.Record, string, bool) {
	pid := rec.StringProp("paneId")
	if pid == "" {
		return rec, "", false
	}
	listed := p.turnGroups(s).of(pid)
	if turns == nil {
		turns = listed
	}
	cur := turnOffset(turns, rec)
	if cur < 0 || len(turns) <= 1 {
		return rec, "", false
	}
	next := cur
	if delta < 0 {
		next = clamp(cur+1, len(turns))
	} else if delta > 0 {
		next = clamp(cur-1, len(turns))
	}
	if at := turnOffset(listed, turns[next]); at >= 0 {
		p.paneTurnIdx[pid] = at
	}
	msg := fmt.Sprintf("Turn %d/%d (h/l page)", len(turns)-next, len(turns))
	return turns[next], msg, true
}

func cardViewKey(rec domain.Record) string {
	if pid := rec.StringProp("paneId"); pid != "" && rec.Kind == "turn" {
		return "pane:" + pid
	}
	return rec.Ref().String()
}

func collapsedViewLabel(mode int) string {
	switch mode {
	case viewTurns:
		return "2/2 Turns"
	default:
		return "1/2 Answer"
	}
}

func collapsedViewLabelCount(mode, count int) string {
	if count <= 1 {
		return "1/1 Answer"
	}
	return collapsedViewLabel(mode)
}

func collapsedViewShort(mode int) string {
	switch mode {
	case viewTurns:
		return "2/2"
	default:
		return "1/2"
	}
}

func modalViewLabel(mode int) string {
	switch mode {
	case viewTurns:
		return "2/3 Turns"
	case viewPTY:
		return "3/3 PTY"
	default:
		return "1/3 Answer"
	}
}

func modalViewLabelCount(mode, count int) string {
	if count <= 1 {
		return "1/1 Answer"
	}
	return modalViewLabel(mode)
}

func clamp(i, n int) int {
	if n <= 0 {
		return 0
	}
	return max(0, min(i, n-1))
}
