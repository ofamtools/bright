package app

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mattn/go-runewidth"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	uipage "ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/agents"
	"ofam.dev/mabuchii/internal/page/tasks"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-term/vt"
)

// Contract for task-9134db53 (AC-3, AC-6..AC-12). Locked in step 2: do not edit.
//
// Everything is driven by keystrokes and checked against the store, the projected Facts
// or the rendered cell grid. The file names no Dots symbol, so it compiles before the
// component exists. Facts are read through their JSON contract (dotFocused, dotCount,
// dotKind, dotId).
//
// The owner task links to four records through reference properties, so its Dots have
// one fixed order: pull request, document, question, parent task.

var (
	dotsOwner    = domain.Ref{Kind: "task", ID: "dots-owner"}
	dotsTurn     = domain.Ref{Kind: "turn", ID: "dots-turn"}
	dotsIsolated = domain.Ref{Kind: "task", ID: "dots-isolated"}
	dotsPR       = domain.Ref{Kind: "pr", ID: "dots-pr"}
	dotsDoc      = domain.Ref{Kind: "document", ID: "dots-doc"}
	dotsQuestion = domain.Ref{Kind: "question", ID: "dots-question"}
	dotsPeer     = domain.Ref{Kind: "task", ID: "dots-peer"}

	dotsLinked = []domain.Ref{dotsPR, dotsDoc, dotsQuestion, dotsPeer}
)

var dotsTitles = map[domain.Ref]string{
	dotsPR:       "Linked change",
	dotsDoc:      "Linked guide",
	dotsQuestion: "Linked question",
	dotsPeer:     "Linked parent",
}

// Right edge of the main region: the Inspector takes the last 36 columns.
const dotsMainW = uiW - 36

func dotsSeed(t *testing.T, st *store.Store) {
	t.Helper()
	ctx := context.Background()
	links := func(extra map[string]any) map[string]any {
		extra["prId"], extra["documentId"], extra["questionId"] = dotsPR.ID, dotsDoc.ID, dotsQuestion.ID
		return extra
	}
	for _, r := range []struct {
		ref   domain.Ref
		props map[string]any
	}{
		{dotsPR, map[string]any{"title": dotsTitles[dotsPR], "status": "open"}},
		{dotsDoc, map[string]any{"title": dotsTitles[dotsDoc]}},
		{dotsQuestion, map[string]any{"title": dotsTitles[dotsQuestion], "status": "open", "direction": "from_agent"}},
		{dotsPeer, map[string]any{"title": dotsTitles[dotsPeer], "status": "done", "level": 1, "order": 9000}},
		{dotsOwner, links(map[string]any{"title": "Dots owner", "status": "todo", "level": 2, "order": 9010, "parentId": dotsPeer.ID})},
		{dotsIsolated, map[string]any{"title": "Dots isolated", "status": "todo", "level": 1, "order": 9020}},
		{dotsTurn, links(map[string]any{"title": "Dots turn", "prompt": "Dots prompt", "status": "answered"})},
	} {
		if _, err := st.Create(ctx, r.ref.Kind, r.ref.ID, r.props); err != nil {
			t.Fatalf("create %s: %v", r.ref, err)
		}
	}
}

func newDotsUI(t *testing.T) *uiHarness {
	t.Helper()
	h := newUI(t)
	dotsSeed(t, h.st)
	h.screen()
	return h
}

// --- harness additions ---

type dotFacts struct {
	Focused bool   `json:"dotFocused"`
	Count   int    `json:"dotCount"`
	Kind    string `json:"dotKind"`
	ID      string `json:"dotId"`
}

func (h *uiHarness) dotFacts() dotFacts {
	h.t.Helper()
	h.screen()
	raw, err := json.Marshal(h.a.currentFacts())
	if err != nil {
		h.t.Fatal(err)
	}
	var f dotFacts
	if err := json.Unmarshal(raw, &f); err != nil {
		h.t.Fatal(err)
	}
	return f
}

func (h *uiHarness) wantDot(ref domain.Ref) {
	h.t.Helper()
	if f := h.dotFacts(); !f.Focused || f.Kind != ref.Kind || f.ID != ref.ID {
		h.t.Fatalf("focused Dot = %+v, want %s (status %q)", f, ref, h.a.ui.statusMsg)
	}
}

func (h *uiHarness) wantNoDot() {
	h.t.Helper()
	if f := h.dotFacts(); f.Focused || f.Kind != "" || f.ID != "" {
		h.t.Fatalf("a Dot is still focused: %+v", f)
	}
}

// wantStatus checks the message and that it is, or is not, an error.
func (h *uiHarness) wantStatus(want string, isErr bool) {
	h.t.Helper()
	if !strings.Contains(h.a.ui.statusMsg, want) || h.a.ui.statusIsErr != isErr {
		h.t.Fatalf("status = %q (error %v), want %q (error %v)", h.a.ui.statusMsg, h.a.ui.statusIsErr, want, isErr)
	}
}

// focusDot steps with `.` until ref is focused.
func (h *uiHarness) focusDot(ref domain.Ref) {
	h.t.Helper()
	h.press(".")
	for f := h.dotFacts(); f.Focused; f = h.dotFacts() {
		if f.Kind == ref.Kind && f.ID == ref.ID {
			return
		}
		h.press(".")
	}
	h.t.Fatalf("`.` never reached %s (status %q)", ref, h.a.ui.statusMsg)
}

// on opens a page with its cursor on ref.
func (h *uiHarness) on(page pageID, ref domain.Ref) {
	h.t.Helper()
	index := func(recs []domain.Record) int {
		return slices.IndexFunc(recs, func(r domain.Record) bool { return r.Ref() == ref })
	}
	h.a.refreshCacheIfNeeded()
	switch page {
	case pageTasks:
		h.a.openHostedPage(page, tasks.SelectTask(index(h.a.ui.cache.tasks)))
	case pageFeed:
		h.a.openHostedPage(pageFeed, uipage.Show{Record: h.get(ref.Kind, ref.ID)})
	case pageShow:
		h.a.openRecordShow(ref)
	case pageData:
		h.focus(ref.Kind, ref.ID)
	default:
		h.t.Fatalf("no way to focus a record on %s", page)
	}
	h.screen()
	if rec, ok := h.a.focusedRecord(); !ok || rec.Ref() != ref {
		h.t.Fatalf("%s is not focused on %s", ref, page)
	}
}

func (h *uiHarness) setSetting(id string, value any) {
	h.t.Helper()
	ref := domain.Ref{Kind: "setting", ID: id}
	if _, err := h.st.SetProperty(context.Background(), ref, "value", value); err != nil {
		h.t.Fatalf("setting %s must be seeded: %v", id, err)
	}
	h.screen()
}

func (h *uiHarness) dotStyle() string {
	h.t.Helper()
	return h.get("setting", "ui.dot_style").StringProp("value")
}

// region is a rectangle of rendered cells.
type region struct {
	name string
	rows [][]vt.Cell
}

func (h *uiHarness) regions() (main, inspector region) {
	h.t.Helper()
	h.screen()
	snap := h.term.Snapshot(nil)
	main.name, inspector.name = "main", "inspector"
	for y := 1; y < snap.Rows-1; y++ {
		row := snap.Cells[y*snap.Cols : (y+1)*snap.Cols]
		main.rows = append(main.rows, row[:dotsMainW])
		inspector.rows = append(inspector.rows, row[dotsMainW:])
	}
	return main, inspector
}

func rowText(row []vt.Cell) string {
	var b strings.Builder
	for _, c := range row {
		if c.Width == 0 {
			continue
		}
		if c.Rune == 0 {
			b.WriteByte(' ')
		} else {
			b.WriteRune(c.Rune)
		}
	}
	return b.String()
}

func (r region) text() string {
	var b strings.Builder
	for _, row := range r.rows {
		b.WriteString(strings.TrimRight(rowText(row), " ") + "\n")
	}
	return b.String()
}

// line returns the first row containing want.
func (r region) line(want string) string {
	for l := range strings.SplitSeq(r.text(), "\n") {
		if strings.Contains(l, want) {
			return l
		}
	}
	return ""
}

type dotBlock struct {
	glyph  rune
	color  vt.Color
	filled bool
}

// blockAt reports a compact 1-cell Dot at x: either a bold foreground-colored icon on
// ambient background (normal/plain dots) or a bold pal.Bg-on-color chip (focused or
// emphasized alert status).
func blockAt(row []vt.Cell, x int, pal render.Palette) (dotBlock, bool) {
	if x < 0 || x >= len(row) {
		return dotBlock{}, false
	}
	c := row[x]
	if c.Rune == ' ' || c.Rune == 0 || c.Width != 1 || c.Attrs&vt.AttrBold == 0 {
		return dotBlock{}, false
	}
	if c.FG == pal.Bg && c.BG != pal.Bg && c.BG != pal.Surface && c.BG != pal.SurfaceHi {
		return dotBlock{glyph: c.Rune, color: c.BG, filled: true}, true
	}
	return dotBlock{glyph: c.Rune, color: c.FG, filled: false}, true
}

// pillBlockAt reports a legacy 3-cell pill Dot at x (used when ui.dot_pill_blocks=true).
func pillBlockAt(row []vt.Cell, x int, pal render.Palette) (dotBlock, bool) {
	if x < 1 || x+3 >= len(row) {
		return dotBlock{}, false
	}
	l, m, r := row[x], row[x+1], row[x+2]
	ok := l.BG == m.BG && m.BG == r.BG && row[x-1].BG != m.BG && row[x+3].BG != m.BG &&
		l.Rune == ' ' && r.Rune == ' ' && m.Rune != ' ' && m.Rune != 0 && m.Width == 1 &&
		m.FG == pal.Bg && m.Attrs&vt.AttrBold != 0
	return dotBlock{glyph: m.Rune, color: m.BG, filled: true}, ok
}

// strip finds the row that holds exactly the wanted compact 1-cell Dots with no gaps between them.
func (r region) strip(want []dotBlock, pal render.Palette) (y int, ok bool) {
	if len(want) == 0 {
		return 0, false
	}
	for y, row := range r.rows {
		for x := 0; x+len(want) <= len(row); x++ {
			match := true
			for i, w := range want {
				b, isDot := blockAt(row, x+i, pal)
				if !isDot || b != w {
					match = false
					break
				}
			}
			if !match {
				continue
			}
			// Ensure no extra compact dot is immediately glued onto either side (ignoring '‹').
			if x > 0 {
				if prev := row[x-1]; prev.Rune != ' ' && prev.Rune != 0 && prev.Rune != '‹' {
					continue
				}
			}
			if end := x + len(want); end < len(row) {
				if next := row[end]; next.Rune != ' ' && next.Rune != 0 {
					continue
				}
			}
			return y, true
		}
	}
	return 0, false
}

// byTypeStrip finds consecutive rows that each render one noun-type dot row with its
// expected compact 1-cell block (default ui.dot_layout="by_type" per deci-303cf729).
func (r region) byTypeStrip(want []dotBlock, pal render.Palette) (y int, ok bool) {
	if len(want) == 0 || len(r.rows) < len(want) {
		return 0, false
	}
	rowHas := func(row []vt.Cell, w dotBlock) bool {
		for x := range row {
			b, isDot := blockAt(row, x, pal)
			if !isDot || b != w {
				continue
			}
			if x > 0 {
				if prev := row[x-1]; prev.Rune != ' ' && prev.Rune != 0 && prev.Rune != '‹' {
					continue
				}
			}
			if x+1 < len(row) {
				if next := row[x+1]; next.Rune != ' ' && next.Rune != 0 {
					continue
				}
			}
			return true
		}
		return false
	}
	for start := 0; start+len(want) <= len(r.rows); start++ {
		match := true
		for i, w := range want {
			if !rowHas(r.rows[start+i], w) {
				match = false
				break
			}
		}
		if match {
			return start, true
		}
	}
	return 0, false
}

func (h *uiHarness) wantByTypeStrip(r region, want []dotBlock) int {
	h.t.Helper()
	y, ok := r.byTypeStrip(want, h.a.ui.cache.palette)
	if !ok {
		var glyphs []string
		for _, b := range want {
			glyphs = append(glyphs, string(b.glyph))
		}
		h.t.Fatalf("%s region has no by-type Dot rows %q with the expected colours:\n%s", r.name, glyphs, r.text())
	}
	return y
}

func (h *uiHarness) wantStrip(r region, want []dotBlock) int {
	h.t.Helper()
	y, ok := r.strip(want, h.a.ui.cache.palette)
	if !ok {
		var glyphs []string
		for _, b := range want {
			glyphs = append(glyphs, string(b.glyph))
		}
		h.t.Fatalf("%s region has no Dot strip %q with the expected colours:\n%s", r.name, glyphs, r.text())
	}
	return y
}

func (h *uiHarness) noun(kind string) domain.NounSchema {
	h.t.Helper()
	return store.RecordToNounSchema(h.get("noun", kind))
}

// blocks projects refs to the compact 1-cell icons they must render as; focus is -1 for none.
func (h *uiHarness) blocks(focus int, refs ...domain.Ref) []dotBlock {
	h.t.Helper()
	pal := h.a.ui.cache.palette
	var out []dotBlock
	for i, ref := range refs {
		schema := h.noun(ref.Kind)
		glyph := []rune(schema.Icon)[0]
		if runewidth.RuneWidth(glyph) != 1 {
			glyph = '•'
		}
		status := h.get(ref.Kind, ref.ID).StringProp("status")
		token := schema.Color
		if status != "" {
			token = status
		}
		col := pal.SemanticColor(token)
		filled := render.DotStatusEmphasized(status)
		if i == focus {
			col = pal.Focus
			filled = true
		}
		out = append(out, dotBlock{glyph: glyph, color: col, filled: filled})
	}
	return out
}

var dotsSurfaces = []struct {
	page  pageID
	owner domain.Ref
	dots  []domain.Ref
}{
	{pageTasks, dotsOwner, dotsLinked},
	{pageFeed, dotsTurn, dotsLinked[:3]},
	{pageShow, dotsOwner, dotsLinked},
}

// --- AC-6: populated rendering and stepping ---

func TestDotsRenderInlineAndInInspector(t *testing.T) {
	for _, tc := range dotsSurfaces {
		t.Run(string(tc.page), func(t *testing.T) {
			h := newDotsUI(t)
			h.on(tc.page, tc.owner)
			main, insp := h.regions()
			if want := "DOTS (" + string(rune('0'+len(tc.dots))) + ")"; !strings.Contains(insp.text(), want) {
				t.Errorf("Inspector must show %q:\n%s", want, insp.text())
			}
			want := h.blocks(-1, tc.dots...)
			h.wantByTypeStrip(insp, want)
			h.wantByTypeStrip(main, want)
			if strings.Contains(main.text(), "enter open · ; actions · esc clear") {
				t.Error("the detail line must wait for a focused Dot")
			}
			if f := h.dotFacts(); f.Focused || f.Count != len(tc.dots) {
				t.Errorf("facts = %+v, want %d unfocused Dots", f, len(tc.dots))
			}
		})
	}
}

func TestDotsInspectorCoversEveryPage(t *testing.T) {
	h := newDotsUI(t)
	for _, page := range []pageID{pageFocus, pageFeed, pageTasks, pagePipelines, pageData, pageConfig, pageQuestions} {
		h.a.ui.page = page
		if _, insp := h.regions(); !strings.Contains(insp.text(), "DOTS (") {
			t.Errorf("Inspector on %s shows no DOTS section", page)
		}
	}
}

func TestDotsFollowTheLiveNounSchema(t *testing.T) {
	h := newDotsUI(t)
	h.on(pageData, dotsOwner)
	// A wide icon would break the three-cell grid, so it falls back to one narrow dot.
	for _, icon := range []string{"%", "🚀"} {
		if _, err := h.st.SetProperty(context.Background(), domain.Ref{Kind: "noun", ID: "pr"}, "icon", icon); err != nil {
			t.Fatal(err)
		}
		h.screen()
		want := h.blocks(-1, dotsLinked...)
		_, insp := h.regions()
		h.wantByTypeStrip(insp, want)
	}
	// Without a status, the noun colour fills the block.
	if _, err := h.st.SetProperty(context.Background(), domain.Ref{Kind: "noun", ID: "document"}, "color", "rose"); err != nil {
		t.Fatal(err)
	}
	h.screen()
	want := h.blocks(-1, dotsLinked...)
	if want[1].color != h.a.ui.cache.palette.Rose {
		t.Fatal("the fixture document must have no status")
	}
	_, insp := h.regions()
	h.wantByTypeStrip(insp, want)
}

func TestDotsStepThroughEveryDotAndBackOut(t *testing.T) {
	for _, tc := range dotsSurfaces {
		t.Run(string(tc.page), func(t *testing.T) {
			h := newDotsUI(t)
			h.on(tc.page, tc.owner)
			n := len(tc.dots)
			for i, ref := range tc.dots {
				h.press(".")
				h.wantDot(ref)
				main, insp := h.regions()
				h.wantByTypeStrip(insp, h.blocks(i, tc.dots...))
				h.wantByTypeStrip(main, h.blocks(i, tc.dots...))
				title := dotsTitles[ref]
				detail := main.line("↳")
				if !strings.Contains(detail, title) || !strings.Contains(detail, "enter open · ; actions · esc clear") {
					t.Errorf("detail line must name %q and its keys: %q", title, detail)
				}
				badge := "DOT " + string(rune('1'+i)) + "/" + string(rune('0'+n)) + " · " + ref.Kind + " · " + title
				if !strings.Contains(h.screen(), badge) {
					t.Errorf("status bar must show %q", badge)
				}
				if !strings.Contains(insp.text(), "FOCUSED DOT") {
					t.Error("Inspector must show the FOCUSED DOT section")
				}
			}
			h.press(".") // past the last Dot: back to the record
			h.wantNoDot()
			main, _ := h.regions()
			h.wantByTypeStrip(main, h.blocks(-1, tc.dots...))
			for i := n - 1; i >= 0; i-- {
				h.press(",")
				h.wantDot(tc.dots[i])
			}
			h.press(",")
			h.wantNoDot()
		})
	}
}

func TestDotFocusIsVisibleWithoutTheInspector(t *testing.T) {
	h := newDotsUI(t)
	h.on(pageData, dotsOwner)
	h.press("I", ".")
	if scr := h.screen(); strings.Contains(scr, "INSPECTOR") || !strings.Contains(scr, "DOT 1/4") {
		t.Errorf("the status bar must keep showing the focused Dot:\n%s", scr)
	}
}

// --- AC-7: opening ---

func TestDotsOpenLinkedRecords(t *testing.T) {
	surfaces := append(slices.Clone(dotsSurfaces), dotsSurfaces[0])
	surfaces[len(surfaces)-1].page = pageData
	for _, tc := range surfaces {
		t.Run(string(tc.page), func(t *testing.T) {
			h := newDotsUI(t)
			for _, keys := range [][]string{{"enter"}, {"g", "d"}} {
				for _, ref := range tc.dots {
					if ref == dotsQuestion {
						continue
					}
					h.on(tc.page, tc.owner)
					h.focusDot(ref)
					h.press(keys...)
					if ref == dotsPeer {
						if rec, _ := h.a.focusedRecord(); h.a.ui.page != pageTasks || rec.Ref() != ref || h.a.ui.statusIsErr {
							t.Fatalf("%v: on %s focused %s (status %q), want %s on Tasks", keys, h.a.ui.page, rec.Ref(), h.a.ui.statusMsg, ref)
						}
						h.wantNoDot()
						if tc.page != pageTasks {
							h.press("ctrl+o")
							if rec, _ := h.a.focusedRecord(); h.a.ui.page != tc.page || rec.Ref() != tc.owner {
								t.Errorf("ctrl+o returned to %s on %s, want %s on %s", h.a.ui.page, rec.Ref(), tc.page, tc.owner)
							}
						}
						continue
					}
					if h.a.ui.page != pageShow || h.a.showRef() != ref || h.a.ui.statusIsErr {
						t.Fatalf("%v: on %s showing %s (status %q), want the Show page of %s", keys, h.a.ui.page, h.a.showRef(), h.a.ui.statusMsg, ref)
					}
					h.wantNoDot()
					if main, _ := h.regions(); !strings.Contains(main.text(), dotsTitles[ref]) {
						t.Errorf("Show page must display %q", dotsTitles[ref])
					}
					h.press("backspace")
					if rec, _ := h.a.focusedRecord(); h.a.ui.page != tc.page || rec.Ref() != tc.owner {
						t.Errorf("backspace returned to %s on %s, want %s on %s", h.a.ui.page, rec.Ref(), tc.page, tc.owner)
					}
				}
			}
		})
	}
}

func TestDotsOpenAQuestionOnTheQuestionsPage(t *testing.T) {
	h := newDotsUI(t)
	h.on(pageTasks, dotsOwner)
	h.focusDot(dotsQuestion)
	h.press("enter")
	if rec, _ := h.a.focusedRecord(); h.a.ui.page != pageQuestions || rec.Ref() != dotsQuestion {
		t.Fatalf("on %s with %s, want %s on the Questions page", h.a.ui.page, rec.Ref(), dotsQuestion)
	}
	h.wantNoDot()
}

func TestDotsOpenALivePane(t *testing.T) {
	h := newDotsUI(t)
	// Panes stay out of the store, so this Dot can only come from the multiplexer.
	h.a.mux.SetStateChangeCallback(nil)
	for _, p := range []mux.SpawnOptions{
		{ID: "dots-decoy-a", Title: "Decoy a", TaskID: "task-01"},
		{ID: "dots-live", Title: "Live linked pane", TaskID: dotsOwner.ID},
		{ID: "dots-decoy-b", Title: "Decoy b", TaskID: "task-01"},
	} {
		p.Command, p.Cwd = "cat", t.TempDir()
		if _, err := h.a.mux.Spawn(p); err != nil {
			t.Fatal(err)
		}
	}
	h.on(pageTasks, dotsOwner)
	// Owner decision deci-027f941e: panes default to showInDotBar=never, so running panes are not dots.
	if f := h.dotFacts(); f.Count != 4 {
		t.Fatalf("facts = %+v, want only the four non-pane links by default", f)
	}
	// Opting noun:pane into showInDotBar=live brings the live pane dot back and opens it on Agents.
	if _, err := h.st.SetProperty(context.Background(), domain.Ref{Kind: "noun", ID: "pane"}, domain.ShowInDotBarProp, domain.DotBarLive); err != nil {
		t.Fatal(err)
	}
	h.screen()
	if f := h.dotFacts(); f.Count != 5 {
		t.Fatalf("facts = %+v, want the four links and one live pane when pane showInDotBar=live", f)
	}
	h.a.tell(pageAgents, agents.Workspace("task-01")) // hides the pane until the Dot opens it
	h.focusDot(domain.Ref{Kind: "pane", ID: "dots-live"})
	h.press("enter")
	if rec, _ := h.a.focusedRecord(); h.a.ui.page != pageByPane || rec.ID != "dots-live" {
		t.Fatalf("on %s with %s, want pane dots-live on Panes", h.a.ui.page, rec.Ref())
	}
	if h.a.ui.majorMode != "normal" {
		t.Error("opening a pane Dot must not attach to its terminal")
	}
	h.wantNoDot()
}

// `d` alone deletes a record, so an inactive `g d` chord must not fall through to it.
func TestOpenChordWithoutADotChangesNothing(t *testing.T) {
	for _, owner := range []domain.Ref{dotsOwner, dotsIsolated} {
		h := newDotsUI(t)
		h.on(pageTasks, owner)
		h.press("g", "d")
		if _, err := h.st.Get(context.Background(), owner); err != nil {
			t.Errorf("`g d` without a focused Dot deleted %s: %v", owner, err)
		}
		if h.a.ui.page != pageTasks {
			t.Errorf("`g d` without a focused Dot left for %s", h.a.ui.page)
		}
	}
}

// --- AC-8: Dot-scoped actions ---

func (h *uiHarness) chooseAction(id string) {
	h.t.Helper()
	h.text(id)
	for i, sp := range h.a.overlayActionsList(h.a.currentFacts()) {
		if sp.ID == id {
			for ; i > 0; i-- {
				h.press("ctrl+n")
			}
			pickFocused(h.a)
			return
		}
	}
	h.t.Fatalf("contextual actions do not offer %q", id)
}

func (h *uiHarness) offers(id string) bool {
	return slices.ContainsFunc(h.a.overlayActionsList(h.a.currentFacts()), func(sp catalog.ActionSpec) bool { return sp.ID == id })
}

func TestDotActionsTargetTheFocusedDot(t *testing.T) {
	h := newDotsUI(t)
	h.on(pageTasks, dotsOwner)
	h.press(";")
	if h.offers("pr.approve") || !h.offers("task.cycle_status") {
		t.Error("without a focused Dot, `;` must offer the task's own actions")
	}
	h.press("esc", "esc")

	h.focusDot(dotsPR)
	h.press(";")
	if scr := h.screen(); !strings.Contains(scr, "Contextual Actions · "+dotsTitles[dotsPR]) {
		t.Errorf("the overlay must name its target:\n%s", scr)
	}
	if !h.offers("pr.diff") || !h.offers("pr.approve") || h.offers("task.cycle_status") {
		t.Error("`;` on a pull request Dot must offer pull request actions only")
	}
	h.chooseAction("pr.approve")
	if got := h.get("pr", dotsPR.ID).StringProp("status"); got != "approved" {
		t.Errorf("pull request status = %q, want approved (status %q)", got, h.a.ui.statusMsg)
	}
	if got := h.get("task", dotsOwner.ID).StringProp("status"); got != "todo" {
		t.Errorf("the parent task changed to %q", got)
	}
}

func TestDotEditOpensTheDotsForm(t *testing.T) {
	h := newDotsUI(t)
	h.on(pageTasks, dotsOwner)
	h.focusDot(dotsDoc)
	h.press(";")
	h.chooseAction("record.set")
	h.wantForm()
	if got := h.value("title"); got != dotsTitles[dotsDoc] {
		t.Errorf("the form edits %q, want %q", got, dotsTitles[dotsDoc])
	}
}

func TestDotDeleteSparesTheParent(t *testing.T) {
	h := newDotsUI(t)
	h.on(pageTasks, dotsOwner)
	h.focusDot(dotsDoc)
	h.press(";")
	h.chooseAction("record.delete")
	if h.a.ui.overlay != overlayConfirm {
		t.Fatalf("expected confirmation dialog for destructive record.delete, got overlay %q", h.a.ui.overlay)
	}
	h.press("y")
	ctx := context.Background()
	owner, err := h.st.Get(ctx, dotsOwner)
	if err != nil || owner.BoolProp("archived") {
		t.Errorf("deleting a Dot's record affected its parent: err=%v archived=%v", err, owner.BoolProp("archived"))
	}
	if doc, err := h.st.Get(ctx, dotsDoc); err == nil && !doc.BoolProp("archived") {
		t.Errorf("the focused Dot's record is still active (status %q)", h.a.ui.statusMsg)
	}
	if f := h.dotFacts(); f.Count != 3 || f.ID == dotsDoc.ID {
		t.Errorf("facts = %+v, want the deleted/archived Dot gone", f)
	}
}

// --- AC-3, AC-9: settings ---

func TestDotStyleCyclesLive(t *testing.T) {
	h := newDotsUI(t)
	h.on(pageShow, dotsOwner)
	// Show already lists linked titles, so labels are checked together with their mark.
	chip := "● " + dotsTitles[dotsPR]
	wantStyle := func(style string) {
		t.Helper()
		if got := h.dotStyle(); got != style {
			t.Fatalf("ui.dot_style = %q, want %q", got, style)
		}
		for _, r := range func() []region { m, i := h.regions(); return []region{m, i} }() {
			_, blocks := r.byTypeStrip(h.blocks(-1, dotsLinked...), h.a.ui.cache.palette)
			if labels := strings.Contains(r.text(), chip); blocks != (style == "blocks") || labels != (style == "labels") {
				t.Errorf("%s region in style %q: blocks=%v labels=%v", r.name, style, blocks, labels)
			}
		}
	}
	wantStyle("blocks")
	h.press("g", "D")
	wantStyle("labels")
	h.press(".")
	h.wantDot(dotsPR)
	if main, _ := h.regions(); !strings.Contains(main.text(), chip) {
		t.Error("a focused label must stay readable")
	}
	h.press("esc", "g", "D")
	wantStyle("off")
	h.press(".")
	h.wantStatus("Dots hidden", false)
	h.wantNoDot()
	h.press("g", "D")
	wantStyle("blocks")
	h.press("u", "y")
	wantStyle("off")
}

func TestDotStyleIsReachableFromThePalette(t *testing.T) {
	h := newDotsUI(t)
	h.on(pageData, dotsOwner)
	h.palette("dot.cycle_style")
	if got := h.dotStyle(); got != "labels" {
		t.Errorf("ui.dot_style = %q, want labels", got)
	}
}

func TestUnknownDotStyleFallsBackToBlocks(t *testing.T) {
	h := newDotsUI(t)
	h.on(pageTasks, dotsOwner)
	h.setSetting("ui.dot_style", "bogus")
	main, insp := h.regions()
	h.wantByTypeStrip(main, h.blocks(-1, dotsLinked...))
	h.wantByTypeStrip(insp, h.blocks(-1, dotsLinked...))
}

func TestDotLayoutOptOutRestoresSingleLine(t *testing.T) {
	h := newDotsUI(t)
	h.on(pageTasks, dotsOwner)
	h.setSetting("ui.dot_layout", "line")
	main, insp := h.regions()
	h.wantStrip(main, h.blocks(-1, dotsLinked...))
	h.wantStrip(insp, h.blocks(-1, dotsLinked...))
}

func TestDotOrderFewestFirstAndKindOptOut(t *testing.T) {
	h := newDotsUI(t)
	ctx := context.Background()
	owner := domain.Ref{Kind: "task", ID: "dots-qty-owner"}
	if _, err := h.st.Create(ctx, owner.Kind, owner.ID, map[string]any{"title": "Qty owner", "status": "todo", "level": 1, "order": 9030}); err != nil {
		t.Fatal(err)
	}
	for i := range 4 {
		id := "dots-qty-ctx-" + string(rune('a'+i))
		if _, err := h.st.Create(ctx, "context", id, map[string]any{"title": "Ctx " + id, "taskId": owner.ID}); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 2 {
		id := "dots-qty-doc-" + string(rune('a'+i))
		if _, err := h.st.Create(ctx, "document", id, map[string]any{"title": "Doc " + id, "taskId": owner.ID}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.st.Create(ctx, "pr", "dots-qty-pr", map[string]any{"title": "Solo PR", "status": "open", "taskId": owner.ID}); err != nil {
		t.Fatal(err)
	}
	h.on(pageTasks, owner)
	// Default ui.dot_order="qty_asc": 1 PR -> 2 Documents -> 4 Contexts.
	h.press(".")
	h.wantDot(domain.Ref{Kind: "pr", ID: "dots-qty-pr"})
	h.press(".")
	if f := h.dotFacts(); !f.Focused || f.Kind != "document" {
		t.Fatalf("second dot = %+v, want document", f)
	}
	// Opt-out ui.dot_order="kind": HubRank + alphabetical kind puts context first.
	h.press("esc")
	h.setSetting("ui.dot_order", "kind")
	h.press(".")
	if f := h.dotFacts(); !f.Focused || f.Kind != "context" {
		t.Fatalf("with ui.dot_order=kind, first dot = %+v, want context", f)
	}
}

func TestDotPillBlocksOptOutRestoresLegacyPills(t *testing.T) {
	h := newDotsUI(t)
	h.on(pageTasks, dotsOwner)
	h.setSetting("ui.dot_layout", "line")
	h.setSetting("ui.dot_pill_blocks", true)
	main, _ := h.regions()
	pal := h.a.ui.cache.palette
	want := h.blocks(-1, dotsLinked...)
	found := false
	for _, row := range main.rows {
		for x := range row {
			ok := true
			for i, w := range want {
				b, isPill := pillBlockAt(row, x+4*i, pal)
				if !isPill || b.glyph != w.glyph || b.color != w.color {
					ok = false
					break
				}
			}
			if ok {
				found = true
				break
			}
		}
		if found {
			break
		}
	}
	if !found {
		t.Fatalf("expected legacy 3-cell pill blocks when ui.dot_pill_blocks=true:\n%s", main.text())
	}
}

func TestDotMaxWindowFollowsTheFocus(t *testing.T) {
	h := newDotsUI(t)
	h.on(pageTasks, dotsOwner)
	h.setSetting("ui.dot_layout", "line")
	h.setSetting("ui.dot_max", 2)
	main, _ := h.regions()
	y := h.wantStrip(main, h.blocks(-1, dotsLinked[:2]...))
	if line := rowText(main.rows[y]); !strings.Contains(line, "+2") || strings.Contains(line, "‹") {
		t.Errorf("two hidden Dots must show as +2: %q", line)
	}
	for i, ref := range dotsLinked {
		h.press(".")
		h.wantDot(ref)
		main, _ = h.regions()
		found := false
		for start := max(0, i-1); start <= min(i, 2); start++ {
			y, ok := main.strip(h.blocks(i-start, dotsLinked[start:start+2]...), h.a.ui.cache.palette)
			if !ok {
				continue
			}
			found = true
			line := rowText(main.rows[y])
			if strings.Contains(line, "‹") != (start > 0) || strings.Contains(line, "+") != (start < 2) {
				t.Errorf("window at Dot %d has the wrong overflow marks: %q", start+1, line)
			}
		}
		if !found {
			t.Fatalf("focused Dot %d is outside the visible window:\n%s", i+1, main.text())
		}
	}
	// Out-of-range values are clamped, never fatal.
	h.press("esc")
	h.setSetting("ui.dot_max", 9999)
	main, _ = h.regions()
	h.wantStrip(main, h.blocks(-1, dotsLinked...))
}

func TestDotPropsChooseTheOrder(t *testing.T) {
	h := newDotsUI(t)
	h.on(pageTasks, dotsOwner)
	h.setSetting("ui.dot_props", "questionId, documentId")
	h.press(".")
	h.wantDot(dotsQuestion)
	h.press(".")
	h.wantDot(dotsDoc)
	if f := h.dotFacts(); f.Count != 4 {
		t.Errorf("facts = %+v: the other links must stay visible as relations", f)
	}
}

// --- AC-10: empty and error states ---

func TestDotsEmptyState(t *testing.T) {
	h := newDotsUI(t)
	h.on(pageTasks, dotsIsolated)
	main, insp := h.regions()
	if txt := insp.text(); !strings.Contains(txt, "DOTS (0)") || !strings.Contains(txt, "No linked dots") {
		t.Errorf("Inspector must explain the empty state:\n%s", txt)
	}
	empty := main.text()
	for _, key := range []string{".", ","} {
		h.a.setStatus("", false)
		h.press(key)
		h.wantStatus("No linked dots", false)
		h.wantNoDot()
	}
	// An empty strip takes no space: hiding Dots altogether draws the same page.
	h.setSetting("ui.dot_style", "off")
	if main, _ = h.regions(); main.text() != empty {
		t.Errorf("an empty strip changed the page:\n%s\nwithout Dots:\n%s", empty, main.text())
	}
}

func TestDotsSurviveADeletedTarget(t *testing.T) {
	h := newDotsUI(t)
	h.on(pageTasks, dotsOwner)
	h.focusDot(dotsDoc)
	if err := h.st.Delete(context.Background(), dotsDoc); err != nil {
		t.Fatal(err)
	}
	h.press("enter") // whatever this opens, it is never the deleted record
	if h.a.showRef() == dotsDoc {
		t.Errorf("enter opened the deleted record (status %q)", h.a.ui.statusMsg)
	}
	h.press("esc", "esc")
	h.on(pageTasks, dotsOwner)
	if f := h.dotFacts(); f.Count != 3 || f.ID == dotsDoc.ID {
		t.Errorf("facts = %+v, want the deleted Dot gone and its siblings kept", f)
	}

	h.a.runAction("dot.open", map[string]any{"kind": dotsPR.Kind, "id": dotsPR.ID})
	if h.a.ui.page != pageShow || h.a.showRef() != dotsPR {
		t.Fatalf("dot.open with an explicit target: on %s, status %q", h.a.ui.page, h.a.ui.statusMsg)
	}
	h.press("backspace")
	h.a.runAction("dot.open", map[string]any{"kind": dotsDoc.Kind, "id": dotsDoc.ID})
	if !h.a.ui.statusIsErr || h.a.ui.page != pageTasks {
		t.Errorf("opening a deleted record must fail in place: page %s, status %q", h.a.ui.page, h.a.ui.statusMsg)
	}
}

func TestDotsReportAStoreFailureAndRecover(t *testing.T) {
	t.Setenv("MABUCHII_NO_EXEC", "1")
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "dots.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	dotsSeed(t, st)
	m := mux.New(nil)
	t.Cleanup(m.StopAll)
	cat, pipe := catalog.NewDefault(), pipeline.NewEngine(st, nil, nil)
	h := &uiHarness{t: t, st: st, term: vt.New(uiW, uiH)}
	h.a = New(Options{Store: st, Catalog: cat, Mux: m, Pipeline: pipe, Dispatcher: dispatch.New(st, cat, nil, pipe)})
	h.a.SetSize(uiW, uiH)
	h.on(pageTasks, dotsOwner)

	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	rename := func(from, to string) {
		t.Helper()
		if _, err := raw.Exec("ALTER TABLE " + from + " RENAME TO " + to); err != nil {
			t.Fatal(err)
		}
		if err := wroteEverything(ctx, raw, st); err != nil {
			t.Fatal(err)
		}
		if w := h.a.reads.shown(); w != nil {
			_ = w.Sync(ctx)
		}
	}

	rename("relations", "relations_away")
	_, insp := h.regions()
	if txt := insp.text(); !strings.Contains(txt, "DOTS (!)") || !strings.Contains(txt, "! Dots unavailable") {
		t.Errorf("Inspector must report the failure:\n%s", txt)
	}
	h.press(".")
	if !h.a.ui.statusIsErr {
		t.Errorf("`.` must report the failure as an error, got %q", h.a.ui.statusMsg)
	}
	h.wantNoDot()

	rename("relations_away", "relations")
	h.press(".")
	h.wantDot(dotsPR)
	if _, insp = h.regions(); strings.Contains(insp.text(), "Dots unavailable") {
		t.Error("the error must clear once the store answers again")
	}
}

// --- AC-11: esc and row changes ---

func TestEscClearsTheDotBeforeTheFilter(t *testing.T) {
	h := newDotsUI(t)
	h.on(pageTasks, dotsOwner)
	h.press("/")
	h.text("Dots owner")
	h.press("enter")
	h.on(pageTasks, dotsOwner)
	// The filter hides the parent task's row, not its Dot.
	if f := h.dotFacts(); f.Count != 4 {
		t.Fatalf("facts = %+v, want 4 Dots while filtering", f)
	}
	h.focusDot(dotsPeer)
	h.press("esc")
	h.wantNoDot()
	h.wantStatus("Cleared dot focus", false)
	if got := h.a.ui.searchBuf.String(); got != "Dots owner" {
		t.Fatalf("the first esc changed the filter to %q", got)
	}
	h.press("esc")
	if h.a.ui.searchBuf.Len() != 0 {
		t.Error("the second esc must clear the filter")
	}
}

func TestEscClearsPrefixesBeforeTheDot(t *testing.T) {
	h := newDotsUI(t)
	h.on(pageTasks, dotsOwner)
	h.press(".")
	for _, prefix := range []string{"3", "g", "ctrl+w"} {
		h.press(prefix, "esc")
		h.wantDot(dotsPR)
		if h.a.ui.vimCount != 0 || h.a.ui.winPrefixPending || h.a.keymap.Pending() != "" {
			t.Fatalf("esc left the %q prefix pending", prefix)
		}
	}
	h.press("esc")
	h.wantNoDot()
}

func TestEscClosesDotActionsBeforeTheDot(t *testing.T) {
	h := newDotsUI(t)
	h.on(pageTasks, dotsOwner)
	h.press(".", ";", "esc")
	if h.a.ui.overlay != overlayActions || h.a.ui.overlayInsert {
		t.Fatalf("the first esc must leave typing, got overlay=%q insert=%v", h.a.ui.overlay, h.a.ui.overlayInsert)
	}
	h.press("esc")
	if h.a.ui.overlay != overlayNone {
		t.Fatal("the second esc must close the overlay")
	}
	h.wantDot(dotsPR)
	h.press("esc")
	h.wantNoDot()
}

func TestMovingToAnotherRowDropsTheDot(t *testing.T) {
	h := newDotsUI(t)
	for _, move := range [][]string{{"j", "k"}, {"k", "j"}} {
		h.on(pageTasks, dotsOwner)
		h.press(".")
		h.wantDot(dotsPR)
		for _, key := range move {
			h.press(key)
			h.wantNoDot()
		}
		if rec, _ := h.a.focusedRecord(); rec.Ref() != dotsOwner {
			t.Fatalf("%v ended on %s", move, rec.Ref())
		}
	}
}

// --- AC-12: performance ---

// A closed store panics on any query, so these frames can only use cached data.
func TestDotsFramesNeedNoQueries(t *testing.T) {
	for _, tc := range dotsSurfaces {
		t.Run(string(tc.page), func(t *testing.T) {
			h := newDotsUI(t)
			h.on(tc.page, tc.owner)
			h.press(".")
			h.wantDot(tc.dots[0])
			if err := h.st.Close(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("a steady frame queried the store: %v", r)
				}
			}()
			for range 3 {
				main, insp := h.regions()
				h.wantByTypeStrip(main, h.cachedBlocks(0, tc.dots))
				h.wantByTypeStrip(insp, h.cachedBlocks(0, tc.dots))
			}
		})
	}
}

// cachedBlocks is blocks for the unmodified fixture, without reading the store.
func (h *uiHarness) cachedBlocks(focus int, refs []domain.Ref) []dotBlock {
	pal := h.a.ui.cache.palette
	tokens := map[domain.Ref]string{dotsPR: "open", dotsDoc: "emerald", dotsQuestion: "open", dotsPeer: "done"}
	var out []dotBlock
	for i, ref := range refs {
		icon, _, _ := h.a.nounStyle(ref.Kind, pal)
		col := pal.SemanticColor(tokens[ref])
		filled := i == focus
		if filled {
			col = pal.Focus
		}
		out = append(out, dotBlock{glyph: []rune(icon)[0], color: col, filled: filled})
	}
	return out
}

func TestDotsStayInsideTheFrameBudget(t *testing.T) {
	for _, tc := range dotsSurfaces {
		t.Run(string(tc.page), func(t *testing.T) {
			h := newDotsUI(t)
			h.a.SetSize(200, 56)
			h.term = vt.New(200, 56)
			h.on(tc.page, tc.owner)
			h.press(".")
			h.wantDot(tc.dots[0])
			var out bytes.Buffer
			const frames = 60
			took := make([]time.Duration, frames)
			for i := range took {
				start := time.Now()
				out.Reset()
				h.press(".")
				h.a.RenderFrame(&out)
				took[i] = time.Since(start)
			}
			// The middle value, so that a few slow moments of a busy machine do not count.
			slices.Sort(took)
			if middle := took[frames/2]; middle > 5*time.Millisecond {
				t.Errorf("the middle frame took %v, want under 5ms", middle)
			}
		})
	}
}
