package feed

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/composer"
	"ofam.dev/mabuchii/internal/render"
)

// A card opened on a pane shows the turns of that pane, never the pane as a turn without a prompt.
func TestCardOnAPaneShowsItsTurns(t *testing.T) {
	area := render.Rect{W: 110, H: 32}
	at := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	turn := func(id, pane, prompt, response string, after time.Duration) domain.Record {
		return domain.Record{ID: id, Kind: "turn", CreatedAt: at.Add(after), Props: map[string]any{
			"prompt": prompt, "response": response, "paneId": pane, "status": "done",
		}}
	}
	pane := domain.Record{ID: "pane-1", Kind: "pane", Props: map[string]any{"title": "Checkout"}}
	turns := []domain.Record{
		turn("tr-old", "pane-1", "Older question", "Older reply", 0),
		turn("tr-new", "pane-1", "Newest question", "Newest reply", time.Minute),
		turn("tr-other", "pane-2", "Foreign question", "Foreign reply", 2*time.Minute),
	}
	for _, tc := range []struct {
		name   string
		view   int
		turns  []domain.Record
		recent []string
		want   []string // in this order
		absent []string
	}{
		{"answer", viewSummary, turns, nil, []string{"Newest question", "Newest reply"}, []string{"Older question", "Foreign question"}},
		{"turns", viewTurns, turns, nil, []string{"Newest question", "Newest reply", "Older question", "Older reply"}, []string{"Foreign question"}},
		{"answer without turns", viewSummary, nil, []string{"$ make", "all done"}, []string{"RECENT TERMINAL", "$ make", "all done"}, nil},
		{"answer without turns or terminal", viewSummary, nil, nil, []string{"No turns yet — switch to 3 PTY"}, nil},
		{"turns without turns", viewTurns, nil, []string{"$ make"}, []string{"No turns yet — switch to 3 PTY"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := fakeSnap{
				records:  map[string][]domain.Record{"pane": {pane}, "turn": tc.turns},
				recent:   map[string][]string{"pane-1": tc.recent},
				dotFocus: -1,
			}
			_, spec := Specs(composer.New())
			m := spec.New()
			m.Do(page.Show{Record: pane}, s)
			for range tc.view {
				m.Do(CycleView(), s)
			}
			m.Do(page.Settle{W: area.W, H: area.H}, s)
			scr := render.NewScreen(area.W, area.H)
			m.Draw(page.Canvas{Screen: scr, Area: area, Palette: render.DefaultPalette(), Live: true}, s)
			var rows []string
			for y := range area.H {
				rows = append(rows, renderFeedRow(scr, y))
			}
			body := strings.Join(rows, "\n")
			rest := body
			for _, want := range tc.want {
				_, after, ok := strings.Cut(rest, want)
				if !ok {
					t.Fatalf("%q is missing or out of order:\n%s", want, body)
				}
				rest = after
			}
			for _, bad := range append([]string{"(empty prompt)"}, tc.absent...) {
				if strings.Contains(body, bad) {
					t.Errorf("%q must not show:\n%s", bad, body)
				}
			}
		})
	}
}

// dotOwners notes of which records the dots are asked for.
type dotOwners struct {
	fakeSnap
	asked map[domain.Ref]bool
}

func (d dotOwners) Dots(rec domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	d.asked[rec.Ref()] = true
	return d.fakeSnap.Dots(rec)
}

// A pane with turns opens as its newest turn: it is marked read, h and l page through all turns
// of the pane, and the dots are those of the turn. That holds when the filters of Feed leave
// the pane out, and wherever Feed itself was paged to.
func TestCardOnAPanePagesItsTurns(t *testing.T) {
	area := render.Rect{W: 110, H: 32}
	at := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	pane := domain.Record{ID: "pane-1", Kind: "pane", Props: map[string]any{"title": "Checkout"}}
	older := domain.Record{ID: "tr-old", Kind: "turn", CreatedAt: at, Props: map[string]any{
		"prompt": "Older question", "response": "Older reply", "paneId": "pane-1", "status": "done"}}
	newer := domain.Record{ID: "tr-new", Kind: "turn", CreatedAt: at.Add(time.Minute), Props: map[string]any{
		"prompt": "Newest question", "response": "Newest reply", "paneId": "pane-1", "status": "done", "unread": true}}
	for _, tc := range []struct {
		name   string
		flags  map[string]bool
		paged  int
		filter string
	}{
		{"listed", nil, 0, ""},
		{"feed on the older turn", nil, 1, ""},
		{"left out by the live filter", map[string]bool{"feed.hide_exited_panes": true}, 0, ""},
		{"older turn filtered out", nil, 0, "unread"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := dotOwners{asked: map[domain.Ref]bool{}, fakeSnap: fakeSnap{
				records:  map[string][]domain.Record{"pane": {pane}, "turn": {older, newer}},
				dotFocus: -1, flags: tc.flags,
			}}
			full, spec := Specs(composer.New())
			p, m := full.New(), spec.New()
			if tc.filter != "" {
				p.Do(Filter(tc.filter), s)
			}
			for range tc.paged {
				p.Do(page.Column{Step: -1}, s)
			}
			shows := func(turn domain.Record, pager string) {
				t.Helper()
				if got := m.Facts(s).Focused.Ref(); got != turn.Ref() {
					t.Fatalf("the card is on %s, want %s", got, turn.Ref())
				}
				clear(s.asked)
				m.Do(page.Settle{W: area.W, H: area.H}, s)
				scr := render.NewScreen(area.W, area.H)
				m.Draw(page.Canvas{Screen: scr, Area: area, Palette: render.DefaultPalette(), Live: true}, s)
				var body strings.Builder
				for y := range area.H {
					body.WriteString(renderFeedRow(scr, y) + "\n")
				}
				for _, want := range []string{pager, turn.StringProp("response")} {
					if !strings.Contains(body.String(), want) {
						t.Fatalf("%q is missing:\n%s", want, body.String())
					}
				}
				if len(s.asked) != 1 || !s.asked[turn.Ref()] {
					t.Fatalf("dots of %v, want only those of %s", s.asked, turn.Ref())
				}
			}
			read := false
			for _, eff := range m.Do(page.Show{Record: pane}, s) {
				patch, ok := eff.(page.Patch)
				read = read || ok && patch.Ref == newer.Ref() && patch.Props["unread"] == false
			}
			if !read {
				t.Fatal("opening the card must mark its turn read")
			}
			shows(newer, "‹2/2› h/l")
			m.Do(page.Command{Name: "left"}, s)
			shows(older, "‹1/2› h/l")
			m.Do(page.Command{Name: "right"}, s)
			shows(newer, "‹2/2› h/l")
		})
	}
}

// Closed pane cards collapse their f view cycle to a single view (inline and modal),
// while live pane cards keep their full view cycle (2 inline / 3 expanded).
func TestClosedPaneCardCollapsesViewCycleToOne(t *testing.T) {
	area := render.Rect{W: 110, H: 32}
	at := time.Date(2026, 12, 31, 7, 0, 0, 0, time.UTC)

	livePane := domain.Record{ID: "pane-live", Kind: "pane", Props: map[string]any{"title": "Live Worker", "harness": "claude", "runStatus": "running"}}
	closedPane := domain.Record{ID: "pane-closed", Kind: "pane", Props: map[string]any{"title": "Closed Worker", "harness": "claude", "runStatus": "exited"}}
	closedEmpty := domain.Record{ID: "pane-closed-empty", Kind: "pane", Props: map[string]any{"title": "Closed Shell", "harness": "shell", "runStatus": "exited"}}

	liveTurn := domain.Record{ID: "tr-live", Kind: "turn", CreatedAt: at.Add(time.Minute), Props: map[string]any{
		"prompt": "Live prompt", "response": "Live reply", "paneId": "pane-live", "status": "working",
	}}
	closedTurn := domain.Record{ID: "tr-closed", Kind: "turn", CreatedAt: at, Props: map[string]any{
		"prompt": "Closed prompt", "response": "Closed reply", "paneId": "pane-closed", "status": "done",
	}}

	s := fakeSnap{
		records: map[string][]domain.Record{
			"pane": {livePane, closedPane, closedEmpty},
			"turn": {liveTurn, closedTurn},
		},
		live:     []domain.Record{livePane},
		alive:    map[string]bool{"pane-live": true},
		latest:   map[string]time.Time{"pane-live": liveTurn.CreatedAt, "pane-closed": closedTurn.CreatedAt},
		dotFocus: -1,
	}

	fullSpec, modalSpec := Specs(composer.New())
	p, m := fullSpec.New(), modalSpec.New()

	// 1. Live inline card keeps its 2-view f cycle (0 -> 1 -> 0).
	p.Do(page.Settle{W: 140, H: 36}, s)
	if f := p.Facts(s); f.Focused.ID != "tr-live" || f.Extra["viewCount"] != "2" || f.Extra["view"] != "0" {
		t.Fatalf("live inline initial facts = %+v (focused=%s)", f.Extra, f.Focused.ID)
	}
	p.Do(CycleView(), s)
	if f := p.Facts(s); f.Extra["view"] != "1" || f.Extra["lastLabel"] != "2/2 Turns" {
		t.Fatalf("live inline 1st f = %+v, want view=1 / 2/2 Turns", f.Extra)
	}
	p.Do(CycleView(), s)
	if f := p.Facts(s); f.Extra["view"] != "0" || f.Extra["lastLabel"] != "1/2 Answer" {
		t.Fatalf("live inline 2nd f = %+v, want view=0 / 1/2 Answer", f.Extra)
	}

	// 2. Closed inline card collapses to 1 view: f stays at view 0 and hides "f 1/2".
	p.Do(page.Select{Index: 1}, s)
	if f := p.Facts(s); f.Focused.ID != "tr-closed" || f.Extra["viewCount"] != "1" || f.Extra["view"] != "0" {
		t.Fatalf("closed inline initial facts = %+v (focused=%s)", f.Extra, f.Focused.ID)
	}
	p.Do(CycleView(), s)
	if f := p.Facts(s); f.Extra["view"] != "0" || f.Extra["lastLabel"] != "1/1 Answer" {
		t.Fatalf("closed inline after CycleView = %+v, want view=0 / 1/1 Answer", f.Extra)
	}
	p.Do(CycleCardView(closedPane), s)
	if f := p.Facts(s); f.Extra["view"] != "0" || f.Extra["lastLabel"] != "1/1 Answer" {
		t.Fatalf("closed inline after CycleCardView(pane) = %+v, want view=0 / 1/1 Answer", f.Extra)
	}
	scrInline := render.NewScreen(140, 36)
	p.Draw(page.Canvas{Screen: scrInline, Area: render.Rect{W: 140, H: 36}, Palette: render.DefaultPalette(), Live: true}, s)
	var inlineRows []string
	for y := range 36 {
		inlineRows = append(inlineRows, renderFeedRow(scrInline, y))
	}
	inlineBody := strings.Join(inlineRows, "\n")
	if !strings.Contains(inlineBody, "f 1/2") {
		t.Fatalf("live inline card should still show f 1/2:\n%s", inlineBody)
	}
	for _, row := range inlineRows {
		if strings.Contains(row, "Closed Worker") && strings.Contains(row, "f 1/2") {
			t.Fatalf("closed inline card header must not show f 1/2: %q", row)
		}
	}

	// 3. Expanded modal on a closed pane has 1 view (no 2 Turns / 3 PTY); live pane keeps all 3 views.
	m.Do(page.Show{Record: closedPane}, s)
	if f := m.Facts(s); f.Extra["viewCount"] != "1" || f.Extra["view"] != "0" || f.Extra["viewLabel"] != "1/1 Answer" {
		t.Fatalf("closed modal initial facts = %+v", f.Extra)
	}
	m.Do(CycleView(), s)
	m.Do(page.Command{Name: "cycle_view_status"}, s)
	m.Do(page.Click{Kind: "view", Index: viewTurns}, s)
	m.Do(page.Click{Kind: "view", Index: viewPTY}, s)
	if f := m.Facts(s); f.Extra["view"] != "0" || f.Extra["viewLabel"] != "1/1 Answer" {
		t.Fatalf("closed modal must stay on view 0 after f/click, got %+v", f.Extra)
	}
	m.Do(page.Settle{W: area.W, H: area.H}, s)
	scrClosed := render.NewScreen(area.W, area.H)
	m.Draw(page.Canvas{Screen: scrClosed, Area: area, Palette: render.DefaultPalette(), Live: true}, s)
	var closedRows []string
	for y := range area.H {
		closedRows = append(closedRows, renderFeedRow(scrClosed, y))
	}
	closedBody := strings.Join(closedRows, "\n")
	if !strings.Contains(closedBody, "1 Answer") {
		t.Fatalf("closed modal missing 1 Answer:\n%s", closedBody)
	}
	for _, bad := range []string{"2 Turns", "3 PTY", "f cycle view"} {
		if strings.Contains(closedBody, bad) {
			t.Fatalf("closed modal must not show %q:\n%s", bad, closedBody)
		}
	}

	// Closed empty pane says "No turns yet" without suggesting dead 3 PTY.
	m.Do(page.Show{Record: closedEmpty}, s)
	m.Do(page.Settle{W: area.W, H: area.H}, s)
	scrEmpty := render.NewScreen(area.W, area.H)
	m.Draw(page.Canvas{Screen: scrEmpty, Area: area, Palette: render.DefaultPalette(), Live: true}, s)
	var emptyRows []string
	for y := range area.H {
		emptyRows = append(emptyRows, renderFeedRow(scrEmpty, y))
	}
	emptyBody := strings.Join(emptyRows, "\n")
	if !strings.Contains(emptyBody, "No turns yet") || strings.Contains(emptyBody, "3 PTY") {
		t.Fatalf("closed empty pane should show plain 'No turns yet' without 3 PTY:\n%s", emptyBody)
	}

	// Live pane in modal keeps full 3-view cycle (0 -> 1 -> 2 -> 0).
	m.Do(page.Show{Record: livePane}, s)
	if f := m.Facts(s); f.Extra["viewCount"] != "3" || f.Extra["view"] != "0" {
		t.Fatalf("live modal initial facts = %+v", f.Extra)
	}
	m.Do(CycleView(), s)
	if got := m.Facts(s).Extra["view"]; got != "1" {
		t.Fatalf("live modal 1st f = %q, want 1", got)
	}
	m.Do(CycleView(), s)
	if got := m.Facts(s).Extra["view"]; got != "2" {
		t.Fatalf("live modal 2nd f = %q, want 2", got)
	}
	m.Do(CycleView(), s)
	if got := m.Facts(s).Extra["view"]; got != "0" {
		t.Fatalf("live modal 3rd f = %q, want 0", got)
	}
}

func TestClosedPaneCardSkipViewOptOutAndStatusAliases(t *testing.T) {
	area := render.Rect{W: 110, H: 32}
	at := time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC)

	closedPane := domain.Record{ID: "pane-closed", Kind: "pane", Props: map[string]any{"title": "Closed Worker", "harness": "claude", "runStatus": "closed"}}
	exitedStampPane := domain.Record{ID: "pane-stamped", Kind: "pane", Props: map[string]any{"title": "Stamped Shell", "harness": "shell", "exitedAt": at.Format(time.RFC3339)}}
	closedTurn := domain.Record{ID: "tr-closed", Kind: "turn", CreatedAt: at, Props: map[string]any{
		"prompt": "Closed prompt", "response": "Closed reply", "paneId": "pane-closed", "status": "done",
	}}

	// 1. Default (ui.pane_card_skip_closed_view=true): "closed" status, exitedAt timestamp, and
	//    minimal pane ref without props all collapse to 1/1 Answer.
	sDefault := fakeSnap{
		records: map[string][]domain.Record{
			"pane": {closedPane, exitedStampPane},
			"turn": {closedTurn},
		},
		latest:   map[string]time.Time{"pane-closed": closedTurn.CreatedAt},
		dotFocus: -1,
	}
	fullSpec, modalSpec := Specs(composer.New())
	p, m := fullSpec.New(), modalSpec.New()
	p.Do(page.Settle{W: 140, H: 36}, sDefault)
	p.Do(CycleCardView(domain.Record{Kind: "pane", ID: "pane-closed"}), sDefault)
	if f := p.Facts(sDefault); f.Extra["viewCount"] != "1" || f.Extra["view"] != "0" || f.Extra["lastLabel"] != "1/1 Answer" {
		t.Fatalf("closed pane default minimal ref cycle = %+v, want viewCount=1 view=0 1/1 Answer", f.Extra)
	}
	m.Do(page.Show{Record: exitedStampPane}, sDefault)
	if f := m.Facts(sDefault); f.Extra["viewCount"] != "1" || f.Extra["viewLabel"] != "1/1 Answer" {
		t.Fatalf("exitedAt pane default modal facts = %+v, want 1/1 Answer", f.Extra)
	}

	// 2. Opt-out (ui.pane_card_skip_closed_view=false): restores 2 inline / 3 modal views on closed panes.
	sOptOut := sDefault
	sOptOut.flags = map[string]bool{domain.PaneCardSkipClosedViewSetting: false}
	pOff, mOff := fullSpec.New(), modalSpec.New()
	pOff.Do(page.Settle{W: 140, H: 36}, sOptOut)
	if f := pOff.Facts(sOptOut); f.Extra["viewCount"] != "2" || f.Extra["view"] != "0" {
		t.Fatalf("opt-out closed inline facts = %+v, want viewCount=2 view=0", f.Extra)
	}
	pOff.Do(CycleView(), sOptOut)
	if f := pOff.Facts(sOptOut); f.Extra["view"] != "1" || f.Extra["lastLabel"] != "2/2 Turns" {
		t.Fatalf("opt-out closed inline after f = %+v, want view=1 / 2/2 Turns", f.Extra)
	}

	mOff.Do(page.Show{Record: closedPane}, sOptOut)
	if f := mOff.Facts(sOptOut); f.Extra["viewCount"] != "3" || f.Extra["view"] != "1" {
		t.Fatalf("opt-out closed modal initial facts = %+v, want viewCount=3 view=1", f.Extra)
	}
	mOff.Do(CycleView(), sOptOut)
	if got := mOff.Facts(sOptOut).Extra["view"]; got != "2" {
		t.Fatalf("opt-out closed modal cycled to %q, want 2 (PTY)", got)
	}
	mOff.Do(page.Settle{W: area.W, H: area.H}, sOptOut)
	scr := render.NewScreen(area.W, area.H)
	mOff.Draw(page.Canvas{Screen: scr, Area: area, Palette: render.DefaultPalette(), Live: true}, sOptOut)
	var rows []string
	for y := range area.H {
		rows = append(rows, renderFeedRow(scr, y))
	}
	body := strings.Join(rows, "\n")
	for _, want := range []string{"1 Answer", "2 Turns", "3 PTY"} {
		if !strings.Contains(body, want) {
			t.Fatalf("opt-out closed modal missing %q:\n%s", want, body)
		}
	}

	// Empty closed pane under opt-out restores the 3 PTY hint.
	mOff.Do(page.Show{Record: exitedStampPane}, sOptOut)
	mOff.Do(page.Settle{W: area.W, H: area.H}, sOptOut)
	scrEmpty := render.NewScreen(area.W, area.H)
	mOff.Draw(page.Canvas{Screen: scrEmpty, Area: area, Palette: render.DefaultPalette(), Live: true}, sOptOut)
	var emptyRows []string
	for y := range area.H {
		emptyRows = append(emptyRows, renderFeedRow(scrEmpty, y))
	}
	if emptyBody := strings.Join(emptyRows, "\n"); !strings.Contains(emptyBody, "No turns yet — switch to 3 PTY") {
		t.Fatalf("opt-out empty closed pane missing 3 PTY hint:\n%s", emptyBody)
	}
}
