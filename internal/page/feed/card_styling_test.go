package feed

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/composer"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

func findPatchEffect(effs []page.Effect) (page.Patch, bool) {
	for _, e := range effs {
		if p, ok := e.(page.Patch); ok {
			return p, true
		}
	}
	return page.Patch{}, false
}

func TestFeedPeekingCardEdgesAllFourStatesAndNoFocusColor(t *testing.T) {
	t0 := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	trOld := domain.Record{
		ID: "tr-1", Kind: "turn", CreatedAt: t0,
		Props: map[string]any{"prompt": "Oldest turn", "response": "Oldest answer", "paneId": "p-multi", "status": "done"},
	}
	trMid := domain.Record{
		ID: "tr-2", Kind: "turn", CreatedAt: t0.Add(time.Minute),
		Props: map[string]any{"prompt": "Middle turn", "response": "Middle answer", "paneId": "p-multi", "status": "done"},
	}
	trNew := domain.Record{
		ID: "tr-3", Kind: "turn", CreatedAt: t0.Add(2 * time.Minute),
		Props: map[string]any{"prompt": "Newest turn", "response": "Newest answer", "paneId": "p-multi", "status": "done"},
	}
	trSolo := domain.Record{
		ID: "tr-solo", Kind: "turn", CreatedAt: t0.Add(3 * time.Minute),
		Props: map[string]any{"prompt": "Single turn", "response": "Single answer", "paneId": "p-solo", "status": "done"},
	}

	for _, layout := range []string{"columns", "stacked"} {
		t.Run(layout, func(t *testing.T) {
			s := fakeSnap{
				records: map[string][]domain.Record{
					"turn":    {trOld, trMid, trNew, trSolo},
					"setting": {{ID: "ui.feed_layout", Kind: "setting", Props: map[string]any{"value": layout}}},
				},
				alive:    map[string]bool{"p-multi": true, "p-solo": true},
				latest:   map[string]time.Time{"p-multi": trNew.CreatedAt, "p-solo": trSolo.CreatedAt},
				dotFocus: -1,
			}

			fullSpec, _ := Specs(composer.New())
			p := fullSpec.New()
			pal := render.DefaultPalette()
			area := render.Rect{X: 0, Y: 0, W: 140, H: 40}
			padX := area.X + 3
			contentW := area.W - 6

			boxRectFor := func(rowY, h int) render.Rect {
				if layout == "columns" {
					return ComputeRowCols(padX, rowY, contentW, h).Card
				}
				return render.Rect{X: padX, Y: rowY, W: contentW, H: h}
			}

			drawTopRow := func() (*render.Screen, int, int, render.Rect) {
				p.Do(page.Settle{W: area.W, H: area.H}, s)
				scr := render.NewScreen(area.W, area.H)
				p.Draw(page.Canvas{Screen: scr, Area: area, Palette: pal, Live: true}, s)
				// Skip past the prompt composer box (which starts at padX, y=3).
				startY := 3
				for y := 4; y < area.H; y++ {
					if scr.CellAt(padX, y).Rune == '╰' {
						startY = y + 1
						break
					}
				}
				probe := boxRectFor(0, 6)
				topY := -1
				for y := startY; y < area.H; y++ {
					if scr.CellAt(probe.X, y).Rune == '╭' || scr.CellAt(probe.X+peekEdgeReserve, y).Rune == '╭' {
						topY = y
						break
					}
				}
				if topY < 0 {
					t.Fatalf("could not find top card border")
				}
				botY := -1
				for y := topY + 1; y < area.H; y++ {
					if scr.CellAt(probe.X, y).Rune == '╰' || scr.CellAt(probe.X+peekEdgeReserve, y).Rune == '╰' {
						botY = y
						break
					}
				}
				if botY < 0 {
					t.Fatalf("could not find bottom card border")
				}
				h := botY - topY + 1
				return scr, topY, h, boxRectFor(topY, h)
			}

			checkState := func(name string, wantLeft, wantRight bool) {
				t.Helper()
				scr, topY, h, box := drawTopRow()
				botY := topY + h - 1
				midY := topY + h/2

				if wantLeft {
					if scr.CellAt(box.X, topY).Rune != '─' || scr.CellAt(box.X+1, topY).Rune != '╮' {
						t.Fatalf("%s: left peek top = %q%q, want ─╮", name, scr.CellAt(box.X, topY).Rune, scr.CellAt(box.X+1, topY).Rune)
					}
					if scr.CellAt(box.X, botY).Rune != '─' || scr.CellAt(box.X+1, botY).Rune != '╯' {
						t.Fatalf("%s: left peek bottom = %q%q, want ─╯", name, scr.CellAt(box.X, botY).Rune, scr.CellAt(box.X+1, botY).Rune)
					}
					if scr.CellAt(box.X, midY).Rune != '‹' || scr.CellAt(box.X+1, midY).Rune != '│' {
						t.Fatalf("%s: left peek mid = %q%q, want ‹│", name, scr.CellAt(box.X, midY).Rune, scr.CellAt(box.X+1, midY).Rune)
					}
					if scr.CellAt(box.X+2, topY).Rune != ' ' && scr.CellAt(box.X+2, topY).Rune != 0 {
						t.Fatalf("%s: expected 1-cell gap after left peek, got %q", name, scr.CellAt(box.X+2, topY).Rune)
					}
					if scr.CellAt(box.X+3, topY).Rune != '╭' {
						t.Fatalf("%s: main card top-left after left peek = %q, want ╭", name, scr.CellAt(box.X+3, topY).Rune)
					}
					if rectHasFocusColor(scr, render.Rect{X: box.X, Y: topY, W: 2, H: h}, pal.Focus) {
						t.Fatalf("%s: left peeking edge must never use pal.Focus", name)
					}
				} else {
					if scr.CellAt(box.X, topY).Rune != '╭' {
						t.Fatalf("%s: main card must start at box.X with ╭ when !hasLeft, got %q", name, scr.CellAt(box.X, topY).Rune)
					}
				}

				rx := box.X + box.W - 2
				if wantRight {
					if scr.CellAt(rx, topY).Rune != '╭' || scr.CellAt(rx+1, topY).Rune != '─' {
						t.Fatalf("%s: right peek top = %q%q, want ╭─", name, scr.CellAt(rx, topY).Rune, scr.CellAt(rx+1, topY).Rune)
					}
					if scr.CellAt(rx, botY).Rune != '╰' || scr.CellAt(rx+1, botY).Rune != '─' {
						t.Fatalf("%s: right peek bottom = %q%q, want ╰─", name, scr.CellAt(rx, botY).Rune, scr.CellAt(rx+1, botY).Rune)
					}
					if scr.CellAt(rx, midY).Rune != '│' || scr.CellAt(rx+1, midY).Rune != '›' {
						t.Fatalf("%s: right peek mid = %q%q, want │›", name, scr.CellAt(rx, midY).Rune, scr.CellAt(rx+1, midY).Rune)
					}
					if scr.CellAt(rx-1, topY).Rune != ' ' && scr.CellAt(rx-1, topY).Rune != 0 {
						t.Fatalf("%s: expected 1-cell gap before right peek, got %q", name, scr.CellAt(rx-1, topY).Rune)
					}
					if scr.CellAt(rx-2, topY).Rune != '╮' {
						t.Fatalf("%s: main card top-right before right peek = %q, want ╮", name, scr.CellAt(rx-2, topY).Rune)
					}
					if rectHasFocusColor(scr, render.Rect{X: rx, Y: topY, W: 2, H: h}, pal.Focus) {
						t.Fatalf("%s: right peeking edge must never use pal.Focus", name)
					}
				} else {
					if scr.CellAt(box.X+box.W-1, topY).Rune != '╮' {
						t.Fatalf("%s: main card must end at box right edge with ╮ when !hasRight, got %q", name, scr.CellAt(box.X+box.W-1, topY).Rune)
					}
				}
			}

			// 1. Neither: trSolo has only 1 turn (index 0 because newest overall).
			checkState("neither", false, false)

			// Remove trSolo so p-multi is at top row for clean inspection of the other 3 states.
			s.records["turn"] = []domain.Record{trOld, trMid, trNew}
			p.Do(page.Select{Index: 0}, s)

			// 2. hasLeft only: pOff=0 (trNew, newest of 3 turns; older turns exist to the left).
			checkState("hasLeft only", true, false)

			// 3. Both: press h -> pOff=1 (trMid, middle turn).
			p.Do(page.Column{Step: -1}, s)
			checkState("both left and right", true, true)

			// 4. hasRight only: press h -> pOff=2 (trOld, oldest turn; newer turns exist to the right).
			p.Do(page.Column{Step: -1}, s)
			checkState("hasRight only", false, true)
		})
	}
}

func TestFlipCardClearsUnreadOnShowAndTurnPaging(t *testing.T) {
	t0 := time.Date(2026, 12, 24, 11, 0, 0, 0, time.UTC)
	trOldUnread := domain.Record{
		ID: "tr-1", Kind: "turn", CreatedAt: t0,
		Props: map[string]any{"prompt": "Turn 1", "paneId": "p-1", "status": "done", "unread": true},
	}
	trMidRead := domain.Record{
		ID: "tr-2", Kind: "turn", CreatedAt: t0.Add(time.Minute),
		Props: map[string]any{"prompt": "Turn 2", "paneId": "p-1", "status": "done", "unread": false},
	}
	trNewUnread := domain.Record{
		ID: "tr-3", Kind: "turn", CreatedAt: t0.Add(2 * time.Minute),
		Props: map[string]any{"prompt": "Turn 3", "paneId": "p-1", "status": "done", "unread": true},
	}
	paneRec := domain.Record{
		ID: "p-1", Kind: "pane",
		Props: map[string]any{"title": "Worker", "unread": true},
	}

	s := fakeSnap{
		records: map[string][]domain.Record{
			"turn": {trOldUnread, trMidRead, trNewUnread},
			"pane": {paneRec},
		},
		alive:    map[string]bool{"p-1": true},
		latest:   map[string]time.Time{"p-1": trNewUnread.CreatedAt},
		dotFocus: -1,
	}

	_, modalSpec := Specs(composer.New())
	m := modalSpec.New()

	// Opening an unread turn emits Patch{Ref: tr-3, Props: {"unread": false}}.
	effs := m.Do(page.Show{Record: trNewUnread}, s)
	patch, ok := findPatchEffect(effs)
	if !ok {
		t.Fatalf("flipping unread turn must emit page.Patch, got %+v", effs)
	}
	wantPatch := page.Patch{Ref: trNewUnread.Ref(), Props: map[string]any{"unread": false}}
	if !reflect.DeepEqual(patch, wantPatch) {
		t.Fatalf("show patch = %#v, want %#v", patch, wantPatch)
	}

	// Paging left to tr-2 (already read) must NOT emit a Patch.
	effs = m.Do(page.Command{Name: "left"}, s)
	if _, ok := findPatchEffect(effs); ok {
		t.Fatalf("paging to already-read turn must not emit Patch, got %+v", effs)
	}

	// Paging left to tr-1 (unread) MUST emit Patch{Ref: tr-1, Props: {"unread": false}}.
	effs = m.Do(page.Command{Name: "left"}, s)
	patch, ok = findPatchEffect(effs)
	if !ok {
		t.Fatalf("paging left to unread turn must emit Patch, got %+v", effs)
	}
	wantPatch = page.Patch{Ref: trOldUnread.Ref(), Props: map[string]any{"unread": false}}
	if !reflect.DeepEqual(patch, wantPatch) {
		t.Fatalf("left page patch = %#v, want %#v", patch, wantPatch)
	}

	// Paging right back to tr-2 (read) -> no Patch; right again to tr-3 (still unread in fakeSnap) -> Patch for tr-3.
	effs = m.Do(page.Command{Name: "right"}, s)
	if _, ok := findPatchEffect(effs); ok {
		t.Fatalf("paging right to read turn must not emit Patch, got %+v", effs)
	}
	effs = m.Do(page.Command{Name: "right"}, s)
	patch, ok = findPatchEffect(effs)
	if !ok || patch.Ref != trNewUnread.Ref() || patch.Props["unread"] != false {
		t.Fatalf("paging right to unread turn = %+v, want Patch{Ref: %s, unread: false}", effs, trNewUnread.Ref())
	}

	// Opening an already-read turn must not emit a patch.
	if effs := m.Do(page.Show{Record: trMidRead}, s); func() bool { _, ok := findPatchEffect(effs); return ok }() {
		t.Fatalf("opening read turn must not emit Patch, got %+v", effs)
	}
	// A pane opens on its newest turn. A pane without turns stays a pane.
	effs = m.Do(page.Show{Record: paneRec}, s)
	if patch, ok := findPatchEffect(effs); !ok || patch.Ref != trNewUnread.Ref() || patch.Props["unread"] != false {
		t.Fatalf("opening pane must mark the newest turn read, got %+v", effs)
	}
	delete(s.records, "turn")
	effs = m.Do(page.Show{Record: paneRec}, s)
	if _, ok := findPatchEffect(effs); ok || m.Facts(s).Focused.Ref() != paneRec.Ref() {
		t.Fatalf("pane without turns must keep pane focus without a patch, got %+v", effs)
	}
}

func TestFeedTallerUnflippedCardsTwoPromptSixResponseLines(t *testing.T) {
	t0 := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	tr := domain.Record{
		ID:        "tr-tall",
		Kind:      "turn",
		CreatedAt: t0,
		Props: map[string]any{
			"prompt":   "PromptLine1\nPromptLine2\nPromptLine3Hidden\nPromptLine4Hidden",
			"response": "RespLine1\nRespLine2\nRespLine3\nRespLine4\nRespLine5\nRespLine6\nRespLine7Hidden\nRespLine8Hidden",
			"paneId":   "p-tall",
			"status":   "done",
		},
	}

	for _, layout := range []string{"columns", "stacked"} {
		t.Run(layout, func(t *testing.T) {
			s := fakeSnap{
				records: map[string][]domain.Record{
					"turn":    {tr},
					"setting": {{ID: "ui.feed_layout", Kind: "setting", Props: map[string]any{"value": layout}}},
				},
				alive:    map[string]bool{"p-tall": true},
				latest:   map[string]time.Time{"p-tall": t0},
				dotFocus: -1,
			}
			fullSpec, _ := Specs(composer.New())
			p := fullSpec.New()
			scr := render.NewScreen(140, 36)
			p.Do(page.Settle{W: 140, H: 36}, s)
			p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: 140, H: 36}, Palette: render.DefaultPalette(), Live: true}, s)

			var rows []string
			for y := 0; y < 36; y++ {
				rows = append(rows, renderFeedRow(scr, y))
			}
			full := strings.Join(rows, "\n")

			for _, want := range []string{"PromptLine1", "PromptLine2", "RespLine1", "RespLine2", "RespLine3", "RespLine4", "RespLine5", "RespLine6"} {
				if !strings.Contains(full, want) {
					t.Fatalf("%s unflipped card missing %q:\n%s", layout, want, full)
				}
			}
			for _, hidden := range []string{"PromptLine3Hidden", "PromptLine4Hidden", "RespLine7Hidden", "RespLine8Hidden"} {
				if strings.Contains(full, hidden) {
					t.Fatalf("%s unflipped card must cap at 2 prompt + 6 response lines, found %q:\n%s", layout, hidden, full)
				}
			}
		})
	}
}

func TestFeedDotsRenderDirectlyUnderThreadCardBox(t *testing.T) {
	t0 := time.Date(2026, 12, 24, 13, 0, 0, 0, time.UTC)
	tr := domain.Record{
		ID:        "tr-dots",
		Kind:      "turn",
		CreatedAt: t0,
		Props: map[string]any{
			"prompt":   "Check linked dots placement",
			"response": "Dots sit right under the thread card.",
			"paneId":   "p-dots",
			"status":   "done",
		},
	}
	dots := []domain.DotSpec{
		{Ref: domain.Ref{Kind: "pr", ID: "pr-1"}, Kind: "pr", Glyph: "P", Color: "emerald", Label: "PR #1"},
		{Ref: domain.Ref{Kind: "document", ID: "doc-1"}, Kind: "document", Glyph: "D", Color: "cyan", Label: "Design Doc"},
	}

	for _, layout := range []string{"columns", "stacked"} {
		t.Run(layout, func(t *testing.T) {
			s := fakeSnap{
				records: map[string][]domain.Record{
					"turn":    {tr},
					"setting": {{ID: "ui.feed_layout", Kind: "setting", Props: map[string]any{"value": layout}}},
				},
				alive:    map[string]bool{"p-dots": true},
				latest:   map[string]time.Time{"p-dots": t0},
				dots:     dots,
				dotFocus: -1,
			}

			fullSpec, _ := Specs(composer.New())
			p := fullSpec.New()
			pal := render.DefaultPalette()
			area := render.Rect{X: 0, Y: 0, W: 140, H: 36}
			padX := area.X + 3
			contentW := area.W - 6
			cardX := padX
			if layout == "columns" {
				cardX = ComputeRowCols(padX, 0, contentW, 6).Card.X
			}

			draw := func() (*render.Screen, int, int) {
				p.Do(page.Settle{W: area.W, H: area.H}, s)
				scr := render.NewScreen(area.W, area.H)
				p.Draw(page.Canvas{Screen: scr, Area: area, Palette: pal, Live: true}, s)
				startY := 3
				for y := 4; y < area.H; y++ {
					if scr.CellAt(padX, y).Rune == '╰' {
						startY = y + 1
						break
					}
				}
				topY, botY := -1, -1
				for y := startY; y < area.H; y++ {
					if topY < 0 && scr.CellAt(cardX, y).Rune == '╭' {
						topY = y
					}
					if topY >= 0 && scr.CellAt(cardX, y).Rune == '╰' {
						botY = y
						break
					}
				}
				if topY < 0 || botY < 0 {
					t.Fatalf("could not locate card box borders (top=%d bot=%d)", topY, botY)
				}
				return scr, topY, botY
			}

			// 1. Unfocused dots: rendered at botY+1 (outside & directly under card box) with pal.Bg spacing.
			scr, topY, botY := draw()
			dotsY := botY + 1
			// Confirm dots are NOT inside the box (topY..botY).
			for y := topY; y <= botY; y++ {
				if scr.CellAt(cardX+1, y).Rune == 'P' && scr.CellAt(cardX+1, y).Attrs&vt.AttrBold != 0 && scr.CellAt(cardX+1, y).FG == pal.Bg {
					t.Fatalf("dots must render below box, not inside at y=%d", y)
				}
			}
			// First dot starts directly at cardX: compact 1-cell colored icons with zero space gap (P then D).
			if scr.CellAt(cardX, dotsY).Rune != 'P' || scr.CellAt(cardX, dotsY).FG != pal.Emerald || scr.CellAt(cardX, dotsY).BG != pal.Bg {
				t.Fatalf("expected PR dot directly under card at (%d,%d), got %+v", cardX, dotsY, scr.CellAt(cardX, dotsY))
			}
			if scr.CellAt(cardX+1, dotsY).Rune != 'D' || scr.CellAt(cardX+1, dotsY).FG != pal.Cyan || scr.CellAt(cardX+1, dotsY).BG != pal.Bg {
				t.Fatalf("expected adjacent Doc dot directly under card at (%d,%d), got %+v", cardX+1, dotsY, scr.CellAt(cardX+1, dotsY))
			}

			// 2. Focused dot: dot strip at botY+1 and detail row ("↳ PR #1") at botY+2.
			s.dotFocus = 0
			scr, _, botY = draw()
			dotsY = botY + 1
			if scr.CellAt(cardX, dotsY).BG != pal.Focus || scr.CellAt(cardX, dotsY).FG != pal.Bg {
				t.Fatalf("focused dot must use pal.Focus at (%d,%d), got %+v", cardX, dotsY, scr.CellAt(cardX, dotsY))
			}
			detailRow := renderFeedRow(scr, dotsY+1)
			if !strings.Contains(detailRow, "↳") || !strings.Contains(detailRow, "PR #1") {
				t.Fatalf("expected focused dot detail row directly below dots at y=%d, got %q", dotsY+1, detailRow)
			}
		})
	}
}
