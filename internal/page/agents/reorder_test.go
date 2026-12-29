package agents

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

type reorderWorld struct {
	world
	panes []page.Pane
	flags map[string]bool
}

func newReorderWorld(layout string, count int) *reorderWorld {
	panes := make([]page.Pane, count)
	for i := range count {
		id := fmt.Sprintf("p%d", i)
		panes[i] = page.Pane{
			Record: domain.Record{
				Kind:  "pane",
				ID:    id,
				Props: map[string]any{"title": fmt.Sprintf("Pane %d", i)},
			},
		}
	}
	return &reorderWorld{
		world: world{layout: layout},
		panes: panes,
		flags: map[string]bool{},
	}
}

func (w *reorderWorld) Workspace(string) []page.Pane {
	out := make([]page.Pane, len(w.panes))
	copy(out, w.panes)
	return out
}

func (w *reorderWorld) Flag(setting string, fallback bool) bool {
	if v, ok := w.flags[setting]; ok {
		return v
	}
	return w.world.Flag(setting, fallback)
}

func (w *reorderWorld) applyPatches(effs []page.Effect) map[string]int {
	patched := map[string]int{}
	for _, eff := range effs {
		pt, ok := eff.(page.Patch)
		if !ok {
			continue
		}
		ord, ok := pt.Props["order"].(int)
		if !ok {
			continue
		}
		patched[pt.Ref.ID] = ord
		for i := range w.panes {
			if w.panes[i].Record.ID == pt.Ref.ID {
				props := make(map[string]any, len(w.panes[i].Record.Props)+1)
				for k, v := range w.panes[i].Record.Props {
					props[k] = v
				}
				props["order"] = ord
				w.panes[i].Record.Props = props
			}
		}
	}
	return patched
}

func drawnPaneIDs(p page.Page, s page.Snapshot) []string {
	_, terms := draw(p, s, 120, 30)
	ids := make([]string, len(terms))
	for i, tm := range terms {
		ids[i] = tm.Pane
	}
	return ids
}

func statusText(effs []page.Effect) string {
	for _, eff := range effs {
		if st, ok := eff.(page.Status); ok {
			return st.Text
		}
	}
	return ""
}

func TestGridSwapPrevAcrossRowBoundary(t *testing.T) {
	// 2x2 grid reading order:
	//   [0: p0 (top-left),    1: p1 (top-right)]
	//   [2: p2 (bottom-left), 3: p3 (bottom-right)]
	// Focusing index 2 (row 2, col 1) and swapping previous (-1) must swap with
	// index 1 (row 1, col 2 — top-right), move focus to index 1, and persist order.
	w := newReorderWorld("grid", 4)
	p := Spec().New()
	p.Do(Pane(2), w)

	effs := p.Do(SwapPrev(), w)

	// Immediate in-memory reflection before store round-trip.
	if f := p.Facts(w); f.Pane != 1 || f.Focused.ID != "p2" {
		t.Fatalf("after SwapPrev from slot 2, want Pane=1 Focused=p2, got Pane=%d Focused=%s", f.Pane, f.Focused.ID)
	}
	wantOrder := []string{"p0", "p2", "p1", "p3"}
	if got := drawnPaneIDs(p, w); !slices.Equal(got, wantOrder) {
		t.Fatalf("drawn order before store round-trip = %v, want %v", got, wantOrder)
	}

	// Verify persisted page.Patch order values (10, 20, 30, 40).
	patched := w.applyPatches(effs)
	wantPatched := map[string]int{"p0": 10, "p2": 20, "p1": 30, "p3": 40}
	for id, wantOrd := range wantPatched {
		if patched[id] != wantOrd {
			t.Fatalf("patch order[%s] = %d, want %d (all=%v)", id, patched[id], wantOrd, patched)
		}
	}

	// Fresh Page instance reading persisted order props must reproduce exact order.
	p2 := Spec().New()
	if got := drawnPaneIDs(p2, w); !slices.Equal(got, wantOrder) {
		t.Fatalf("fresh Page drawn order = %v, want %v", got, wantOrder)
	}

	// Status message mentions slot and swap keys.
	st := statusText(effs)
	if !strings.Contains(st, "slot 2/4") || !strings.Contains(st, "< / >") {
		t.Fatalf("status message %q missing slot or key hint", st)
	}
}

func TestGridSwapNextAcrossRowBoundary(t *testing.T) {
	// Focusing index 1 (top-right) and swapping next (+1) swaps with index 2 (bottom-left).
	w := newReorderWorld("grid", 4)
	p := Spec().New()
	p.Do(Pane(1), w)

	effs := p.Do(SwapNext(), w)
	if f := p.Facts(w); f.Pane != 2 || f.Focused.ID != "p1" {
		t.Fatalf("after SwapNext from slot 1, want Pane=2 Focused=p1, got Pane=%d Focused=%s", f.Pane, f.Focused.ID)
	}
	wantOrder := []string{"p0", "p2", "p1", "p3"}
	if got := drawnPaneIDs(p, w); !slices.Equal(got, wantOrder) {
		t.Fatalf("drawn order = %v, want %v", got, wantOrder)
	}
	patched := w.applyPatches(effs)
	if patched["p2"] != 20 || patched["p1"] != 30 {
		t.Fatalf("unexpected patched orders: %v", patched)
	}

	// Tapping SwapNext again moves p1 from slot 2 -> slot 3 (bottom-right).
	effs2 := p.Do(SwapNext(), w)
	if f := p.Facts(w); f.Pane != 3 || f.Focused.ID != "p1" {
		t.Fatalf("after second SwapNext, want Pane=3 Focused=p1, got Pane=%d Focused=%s", f.Pane, f.Focused.ID)
	}
	wantOrder2 := []string{"p0", "p2", "p3", "p1"}
	if got := drawnPaneIDs(p, w); !slices.Equal(got, wantOrder2) {
		t.Fatalf("drawn order after second swap = %v, want %v", got, wantOrder2)
	}
	// Only the two swapped panes (p3 and p1) should be patched since p0/p2 already match stored order.
	patched2 := w.applyPatches(effs2)
	if len(patched2) != 2 || patched2["p3"] != 30 || patched2["p1"] != 40 {
		t.Fatalf("second swap should only patch changed panes, got %v", patched2)
	}
}

func TestSwapAcrossGridPagesAndLayouts(t *testing.T) {
	// 6 panes across two 2x2 grid pages: [p0..p3] and [p4, p5].
	// Swapping p4 (slot 4, page 2 top-left) prev moves it to slot 3 (page 1 bottom-right).
	w := newReorderWorld("grid", 6)
	p := Spec().New()
	p.Do(Pane(4), w)

	effs := p.Do(SwapPrev(), w)
	w.applyPatches(effs)
	if f := p.Facts(w); f.Pane != 3 || f.Focused.ID != "p4" {
		t.Fatalf("cross-page SwapPrev: want Pane=3 Focused=p4, got Pane=%d Focused=%s", f.Pane, f.Focused.ID)
	}
	wantPage1 := []string{"p0", "p1", "p2", "p4"}
	if got := drawnPaneIDs(p, w); !slices.Equal(got, wantPage1) {
		t.Fatalf("page 1 after cross-page swap = %v, want %v", got, wantPage1)
	}

	// Columns layout also reflects reading-order swap cleanly.
	wCols := newReorderWorld("columns", 3)
	pCols := Spec().New()
	pCols.Do(Pane(2), wCols)
	pCols.Do(SwapPrev(), wCols)
	if got := drawnPaneIDs(pCols, wCols); !slices.Equal(got, []string{"p0", "p2", "p1"}) {
		t.Fatalf("columns layout order = %v, want [p0 p2 p1]", got)
	}
}

func TestSwapBoundaryClamping(t *testing.T) {
	w := newReorderWorld("grid", 4)
	p := Spec().New()

	// At index 0, SwapPrev clamps cleanly with a status message and zero patches.
	p.Do(Pane(0), w)
	effs := p.Do(SwapPrev(), w)
	if patched := w.applyPatches(effs); len(patched) != 0 {
		t.Fatalf("boundary SwapPrev at 0 must emit no patches, got %v", patched)
	}
	if f := p.Facts(w); f.Pane != 0 || f.Focused.ID != "p0" {
		t.Fatalf("boundary SwapPrev moved focus: %+v", f)
	}
	if !strings.Contains(statusText(effs), "already first") {
		t.Fatalf("expected 'already first' status, got %q", statusText(effs))
	}

	// At index len-1, SwapNext clamps cleanly with a status message and zero patches.
	p.Do(Pane(3), w)
	effs = p.Do(SwapNext(), w)
	if patched := w.applyPatches(effs); len(patched) != 0 {
		t.Fatalf("boundary SwapNext at last must emit no patches, got %v", patched)
	}
	if f := p.Facts(w); f.Pane != 3 || f.Focused.ID != "p3" {
		t.Fatalf("boundary SwapNext moved focus: %+v", f)
	}
	if !strings.Contains(statusText(effs), "already last") {
		t.Fatalf("expected 'already last' status, got %q", statusText(effs))
	}
}

func TestSwapDisabledByOptOutSetting(t *testing.T) {
	w := newReorderWorld("grid", 4)
	w.flags[settingPaneReorder] = false
	p := Spec().New()
	p.Do(Pane(2), w)

	effs := p.Do(SwapPrev(), w)
	if len(effs) != 0 {
		t.Fatalf("ui.agents_pane_reorder=false must emit no effects, got %+v", effs)
	}
	if f := p.Facts(w); f.Pane != 2 || f.Focused.ID != "p2" {
		t.Fatalf("opt-out changed focus: Pane=%d Focused=%s", f.Pane, f.Focused.ID)
	}
	wantOriginal := []string{"p0", "p1", "p2", "p3"}
	if got := drawnPaneIDs(p, w); !slices.Equal(got, wantOriginal) {
		t.Fatalf("opt-out reordered panes: %v", got)
	}
}

func TestStableSortPreservesUnorderedRelativeOrder(t *testing.T) {
	w := newReorderWorld("grid", 4)
	// Only p2 carries paneOrder; p0, p1, p3 have no explicit order and must stay in
	// their original relative order after p2.
	w.panes[2].Record.Props["paneOrder"] = 10
	p := Spec().New()
	want := []string{"p2", "p0", "p1", "p3"}
	if got := drawnPaneIDs(p, w); !slices.Equal(got, want) {
		t.Fatalf("stable sort order = %v, want %v", got, want)
	}
}

func evalSimpleWhen(expr string, extra map[string]string) bool {
	for raw := range strings.SplitSeq(expr, "&&") {
		c := strings.TrimSpace(raw)
		if c == "" {
			continue
		}
		if lhs, rhs, ok := strings.Cut(c, "!="); ok {
			if extra[strings.TrimSpace(lhs)] == strings.TrimSpace(rhs) {
				return false
			}
			continue
		}
		if lhs, rhs, ok := strings.Cut(c, "=="); ok {
			if extra[strings.TrimSpace(lhs)] != strings.TrimSpace(rhs) {
				return false
			}
			continue
		}
	}
	return true
}

func TestReorderKeyGuardsRespectPipelineSlotAndEmptySlot(t *testing.T) {
	spec := Spec()
	match := func(name string, extra map[string]string) (page.Key, bool) {
		for _, k := range spec.Keys {
			if k.Name == name && k.Mode == "normal" && evalSimpleWhen(k.When, extra) {
				return k, true
			}
		}
		return page.Key{}, false
	}

	// Normal detached pane: < / > and alt+h / alt+l resolve to pane_swap_prev / pane_swap_next.
	normal := map[string]string{"focus": "terminals"}
	for key, wantCmd := range map[string]string{
		"<":         "pane_swap_prev",
		">":         "pane_swap_next",
		"alt+h":     "pane_swap_prev",
		"alt+left":  "pane_swap_prev",
		"alt+l":     "pane_swap_next",
		"alt+right": "pane_swap_next",
	} {
		k, ok := match(key, normal)
		if !ok {
			t.Fatalf("key %q did not match on normal terminal pane", key)
		}
		cmd, _ := k.Intent.(page.Command)
		if cmd.Name != wantCmd {
			t.Fatalf("key %q resolved to %q, want %q", key, cmd.Name, wantCmd)
		}
	}

	// Pipeline slot: < / > stay bound to stage_prev / stage_next; alt+h / alt+l still swap.
	pipe := map[string]string{"focus": "terminals", "pipelineSlot": "true"}
	if k, ok := match("<", pipe); !ok || k.Intent.(page.Command).Name != "stage_prev" {
		t.Fatalf("< on pipelineSlot = (%+v, %v), want stage_prev", k, ok)
	}
	if k, ok := match(">", pipe); !ok || k.Intent.(page.Command).Name != "stage_next" {
		t.Fatalf("> on pipelineSlot = (%+v, %v), want stage_next", k, ok)
	}
	if k, ok := match("alt+h", pipe); !ok || k.Intent.(page.Command).Name != "pane_swap_prev" {
		t.Fatalf("alt+h on pipelineSlot = (%+v, %v), want pane_swap_prev", k, ok)
	}

	// Empty slot and sidebar: none of the swap keys match.
	for _, guards := range []map[string]string{
		{"focus": "terminals", "emptySlot": "true"},
		{"focus": "sidebar"},
		{"focus": "side_dock"},
	} {
		for _, key := range []string{"<", ">", "alt+h", "alt+l", "alt+left", "alt+right"} {
			if k, ok := match(key, guards); ok {
				t.Fatalf("key %q unexpectedly matched under %v: %+v", key, guards, k)
			}
		}
	}
}
