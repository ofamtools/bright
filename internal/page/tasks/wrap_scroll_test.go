package tasks

import (
	"fmt"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

func renderPage(p page.Page, s *fakeSnap, w, h int) string {
	s.w, s.h, s.fw = w, h, w
	p.Do(page.Settle{W: w, H: h}, s)
	scr := render.NewScreen(w, h)
	pal := render.DefaultPalette()
	scr.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: w, H: h}, Palette: pal, Live: true}, s)
	return screenPlain(scr)
}

func sliceColumns(screen string, fromCol, toCol int) string {
	var sb strings.Builder
	for _, line := range strings.Split(strings.TrimSuffix(screen, "\n"), "\n") {
		runes := []rune(line)
		start := min(fromCol, len(runes))
		end := min(toCol, len(runes))
		sb.WriteString(string(runes[start:end]))
		sb.WriteByte('\n')
	}
	return sb.String()
}

func TestNoTitleTruncationWithoutBodyWrapFullAndModal(t *testing.T) {
	fullSpec, modalSpec := Specs()
	full := fullSpec.New()
	modal := modalSpec.New()
	s := newFakeSnap()

	noBodyTitle := "Never clip a task title that has no body property NO_BODY_TAIL"
	longBody := "Long task with full body preserved safely in body property BODY_ONLY_TAIL"
	s.records["task"] = []domain.Record{
		rec("task", "t1", map[string]any{"title": "Focused short task", "status": "todo", "priority": "p1", "level": 1}),
		rec("task", "t2", map[string]any{"title": noBodyTitle, "status": "todo", "priority": "p1", "level": 1}),
		rec("task", "t3", map[string]any{
			"title":    domain.CompactTaskTitle(longBody),
			"body":     longBody,
			"status":   "todo",
			"priority": "p2",
			"level":    1,
		}),
	}

	// Split screen width 100 -> left outline is 42 cols (narrower than 62-char noBodyTitle).
	scr := renderPage(full, s, 100, 24)
	left := sliceColumns(scr, 0, 42)
	if !strings.Contains(left, "NO_BODY_TAIL") {
		t.Fatalf("unfocused task without body must wrap instead of truncating:\n%s", left)
	}
	for _, ln := range strings.Split(left, "\n") {
		if strings.Contains(ln, "Never clip") && strings.Contains(ln, "…") {
			t.Fatalf("body-less task title must never overflow with ellipsis:\n%s", left)
		}
	}
	// Task with body stays compact while unfocused.
	if strings.Contains(left, "BODY_ONLY_TAIL") {
		t.Fatalf("unfocused task with body should stay compact:\n%s", left)
	}

	// Modal also wraps unfocused body-less titles without ellipsis.
	mScr := renderPage(modal, s, 52, 20)
	if !strings.Contains(mScr, "NO_BODY_TAIL") {
		t.Fatalf("modal unfocused body-less task must wrap:\n%s", mScr)
	}
	if strings.Contains(mScr, "BODY_ONLY_TAIL") {
		t.Fatalf("modal unfocused task with body should stay compact:\n%s", mScr)
	}

	// Opt-out via ui.tasks_wrap=false restores single-line truncation on unfocused rows.
	s.flags["ui.tasks_wrap"] = false
	scrOff := renderPage(full, s, 100, 24)
	leftOff := sliceColumns(scrOff, 0, 42)
	if strings.Contains(leftOff, "NO_BODY_TAIL") {
		t.Fatalf("ui.tasks_wrap=false should keep unfocused title single-line:\n%s", leftOff)
	}
}

func TestTitleAndBodySaveIntegrity(t *testing.T) {
	fullSpec, _ := Specs()
	p := fullSpec.New()
	s := newFakeSnap()
	s.records["task"] = []domain.Record{
		rec("task", "t1", map[string]any{"title": "Short", "status": "todo", "level": 1}),
		rec("task", "t2", map[string]any{"title": "Custom Heading", "body": "Original body", "status": "todo", "level": 1}),
	}

	// Editing into a short title keeps full text in title and empty body (no abbreviation).
	p.Do(page.Command{Name: "edit", Arg: "A"}, s)
	for _, r := range " edit" {
		p.Do(page.Type{Rune: r}, s)
	}
	eff := p.Do(page.Command{Name: "commit"}, s)
	patch := eff[1].(page.Patch)
	if patch.Props["title"] != "Short edit" || patch.Props["body"] != "" {
		t.Fatalf("short save patch = %#v", patch.Props)
	}

	// Editing into a long string abbreviates title ONLY while persisting full text in body.
	p.Do(page.Command{Name: "edit", Arg: "A"}, s)
	longSuffix := " and plenty of additional detail so it exceeds seventy two characters easily KEEP_FULL_END"
	for _, r := range longSuffix {
		p.Do(page.Type{Rune: r}, s)
	}
	eff = p.Do(page.Command{Name: "commit"}, s)
	patch = eff[1].(page.Patch)
	wantFull := "Short" + longSuffix
	if patch.Props["body"] != wantFull {
		t.Fatalf("long save lost body content: got %q, want %q", patch.Props["body"], wantFull)
	}
	if patch.Props["title"] != domain.CompactTaskTitle(wantFull) {
		t.Fatalf("long save title = %q, want compact title", patch.Props["title"])
	}

	// Editing a task with custom title + body preserves custom title and updates body.
	p.Do(SelectTask(1), s)
	p.Do(page.Command{Name: "edit", Arg: "A"}, s)
	p.Do(page.Type{Rune: '!'}, s)
	eff = p.Do(page.Command{Name: "commit"}, s)
	patch = eff[1].(page.Patch)
	if _, touchedTitle := patch.Props["title"]; touchedTitle || patch.Props["body"] != "Original body!" {
		t.Fatalf("custom-title save patch = %#v, want body-only update", patch.Props)
	}
}

func TestFocusExpansionHeightCap(t *testing.T) {
	fullSpec, _ := Specs()
	p := fullSpec.New()
	s := newFakeSnap()
	s.flags["ui.tasks_hub_split"] = false

	var lines []string
	for i := 1; i <= 14; i++ {
		lines = append(lines, fmt.Sprintf("BodyLine%02d", i))
	}
	body := strings.Join(lines, "\n")
	s.records["task"] = []domain.Record{
		rec("task", "t1", map[string]any{"title": "Tall task", "body": body, "status": "todo", "priority": "p1", "level": 1}),
		rec("task", "t2", map[string]any{"title": "Sibling below", "status": "todo", "priority": "p2", "level": 1}),
	}

	// Default cap is 8 lines: 7 content lines + muted overflow line (+8 more lines; title + 14 body = 15 lines).
	scr := renderPage(p, s, 80, 26)
	if !strings.Contains(scr, "BodyLine06") {
		t.Fatalf("default 8-line cap should show early body lines:\n%s", scr)
	}
	if strings.Contains(scr, "BodyLine10") {
		t.Fatalf("default 8-line cap must stop expansion before BodyLine10:\n%s", scr)
	}
	if !strings.Contains(scr, "more lines)") {
		t.Fatalf("default cap should show '+N more lines' indicator:\n%s", scr)
	}
	if !strings.Contains(scr, "Sibling below") {
		t.Fatalf("capped expansion must leave room for sibling task:\n%s", scr)
	}

	// Custom cap via ui.tasks_expand_max_lines=4.
	s.records["setting"] = []domain.Record{
		rec("setting", "ui.tasks_expand_max_lines", map[string]any{"value": 4}),
	}
	scr4 := renderPage(p, s, 80, 26)
	if !strings.Contains(scr4, "BodyLine02") || strings.Contains(scr4, "BodyLine04") || !strings.Contains(scr4, "more lines)") {
		t.Fatalf("ui.tasks_expand_max_lines=4 cap failed:\n%s", scr4)
	}

	// Unlimited cap via ui.tasks_expand_max_lines=0 shows all 14 body lines.
	s.records["setting"] = []domain.Record{
		rec("setting", "ui.tasks_expand_max_lines", map[string]any{"value": 0}),
	}
	scr0 := renderPage(p, s, 80, 26)
	if !strings.Contains(scr0, "BodyLine14") || strings.Contains(scr0, "more lines)") {
		t.Fatalf("ui.tasks_expand_max_lines=0 must show all lines:\n%s", scr0)
	}

	// Inline editing is never capped by ui.tasks_expand_max_lines.
	s.records["setting"] = []domain.Record{
		rec("setting", "ui.tasks_expand_max_lines", map[string]any{"value": 3}),
	}
	p.Do(page.Command{Name: "edit", Arg: "A"}, s)
	scrEdit := renderPage(p, s, 80, 26)
	if !strings.Contains(scrEdit, "BodyLine14") {
		t.Fatalf("inline editing must never be capped by ui.tasks_expand_max_lines:\n%s", scrEdit)
	}
	p.Do(page.Command{Name: "commit"}, s)
}

func TestTallFocusedItemNoScrollJoltAndSubRowScrolling(t *testing.T) {
	fullSpec, modalSpec := Specs()
	full := fullSpec.New()
	s := newFakeSnap()
	s.flags["ui.tasks_hub_split"] = false

	// 10 tasks: root t0 plus children t1..t9 (level 2 so 1 line per unfocused task, no root gaps).
	// Task t8 expands to 6 lines when focused.
	s.records["task"] = []domain.Record{
		rec("task", "t0", map[string]any{"title": "Root0", "status": "todo", "level": 1}),
	}
	for i := 1; i <= 9; i++ {
		props := map[string]any{
			"title":    fmt.Sprintf("Child%d", i),
			"status":   "todo",
			"level":    2,
			"parentId": "t0",
		}
		if i == 8 {
			props["title"] = "Tall8Line1"
			props["body"] = "Tall8Line1\nTall8Line2\nTall8Line3\nTall8Line4\nTall8Line5\nTall8Line6_END"
		}
		s.records["task"] = append(s.records["task"], rec("task", fmt.Sprintf("t%d", i), props))
	}

	// Viewport H=11 -> bodyH=10 (lines 0..9). Focus t7 first.
	full.Do(SelectTask(7), s)
	scr0 := renderPage(full, s, 80, 11)
	if got := full.Facts(s).Extra["scroll"]; got != "0" {
		t.Fatalf("at t7 scroll = %s, want 0", got)
	}
	if !strings.Contains(scr0, "Root0") {
		t.Fatalf("Root0 should be visible at top:\n%s", scr0)
	}

	// Move down to t8 (at line 8): expands to 6 lines (lines 8..13), 4 lines past bottom!
	// Focusing t8 MUST NOT jolt scroll!
	full.Do(page.Select{Index: 8}, s)
	scrAt8 := renderPage(full, s, 80, 11)
	f8 := full.Facts(s)
	if f8.Focused.ID != "t8" || f8.Cursor.At != 8 {
		t.Fatalf("expected focus on t8, got %s (at=%d)", f8.Focused.ID, f8.Cursor.At)
	}
	if f8.Extra["scroll"] != "0" {
		t.Fatalf("focusing tall t8 jolted scroll to %s, want 0", f8.Extra["scroll"])
	}
	if !strings.Contains(scrAt8, "Root0") || !strings.Contains(scrAt8, "Tall8Line1") || !strings.Contains(scrAt8, "Tall8Line2") {
		t.Fatalf("expected Root0 + top 2 lines of t8 visible without jolt:\n%s", scrAt8)
	}
	if strings.Contains(scrAt8, "Tall8Line6_END") {
		t.Fatalf("Tall8Line6_END should still be below viewport bottom before sub-scrolling:\n%s", scrAt8)
	}

	// Press j 4 times (Select{Index: 9}): must keep t8 focused and scroll 1 line each step!
	for step := 1; step <= 4; step++ {
		full.Do(page.Select{Index: 9}, s)
		scrStep := renderPage(full, s, 80, 11)
		fs := full.Facts(s)
		if fs.Focused.ID != "t8" || fs.Cursor.At != 8 {
			t.Fatalf("step %d: j jumped focus off overflowing t8 to %s (at=%d)", step, fs.Focused.ID, fs.Cursor.At)
		}
		if fs.Extra["scroll"] != fmt.Sprintf("%d", step) {
			t.Fatalf("step %d: scroll = %s, want %d", step, fs.Extra["scroll"], step)
		}
		wantLine := fmt.Sprintf("Tall8Line%d", step+2)
		if !strings.Contains(scrStep, wantLine) {
			t.Fatalf("step %d: expected %s scrolled into view:\n%s", step, wantLine, scrStep)
		}
	}

	// 5th j: all 6 lines of t8 are now visible -> advances focus to t9!
	full.Do(page.Select{Index: 9}, s)
	renderPage(full, s, 80, 11)
	if got := full.Facts(s).Focused.ID; got != "t9" {
		t.Fatalf("after scrolling all lines of t8, j should move to t9, got %s", got)
	}

	// Now test an item taller than the entire viewport (8 lines in 5-line bodyH) + k reversal!
	sTall := newFakeSnap()
	sTall.flags["ui.tasks_hub_split"] = false
	sTall.records["task"] = []domain.Record{
		rec("task", "a0", map[string]any{"title": "TopTask", "status": "todo", "level": 1}),
		rec("task", "a1", map[string]any{
			"title":    "Huge1",
			"body":     "Huge1\nHuge2\nHuge3\nHuge4\nHuge5\nHuge6\nHuge7\nHuge8_BOT",
			"status":   "todo",
			"level":    2,
			"parentId": "a0",
		}),
		rec("task", "a2", map[string]any{"title": "AfterHuge", "status": "todo", "level": 2, "parentId": "a0"}),
	}
	pTall := fullSpec.New()
	// H=6 -> bodyH=5. Focus a1 (lines 1..8, 8 lines tall in 5-line viewport).
	pTall.Do(SelectTask(1), sTall)
	renderPage(pTall, sTall, 80, 6)
	if pTall.Facts(sTall).Extra["scroll"] != "0" {
		t.Fatalf("focusing a1 at line 1 should keep scroll=0, got %s", pTall.Facts(sTall).Extra["scroll"])
	}
	// Press j 4 times to scroll topLine to 4 (a1 occupies 1..8, viewport is [4, 9), lines 1..3 hidden above top!).
	for step := 1; step <= 4; step++ {
		pTall.Do(page.Select{Index: 2}, sTall)
		renderPage(pTall, sTall, 80, 6)
		if pTall.Facts(sTall).Focused.ID != "a1" || pTall.Facts(sTall).Extra["scroll"] != fmt.Sprintf("%d", step) {
			t.Fatalf("down step %d: focused=%s scroll=%s", step, pTall.Facts(sTall).Focused.ID, pTall.Facts(sTall).Extra["scroll"])
		}
	}
	// Now press k 3 times (Select{Index: 0}): must keep a1 focused while scrolling topLine 4 -> 3 -> 2 -> 1!
	for _, wantScroll := range []string{"3", "2", "1"} {
		pTall.Do(page.Select{Index: 0}, sTall)
		renderPage(pTall, sTall, 80, 6)
		if pTall.Facts(sTall).Focused.ID != "a1" || pTall.Facts(sTall).Extra["scroll"] != wantScroll {
			t.Fatalf("k reversal: focused=%s scroll=%s, want a1 scroll=%s", pTall.Facts(sTall).Focused.ID, pTall.Facts(sTall).Extra["scroll"], wantScroll)
		}
	}
	// Next k: top line of a1 (line 1) is now visible at topLine=1 -> moves focus to a0!
	pTall.Do(page.Select{Index: 0}, sTall)
	renderPage(pTall, sTall, 80, 6)
	if pTall.Facts(sTall).Focused.ID != "a0" {
		t.Fatalf("k after reaching top of a1 should focus a0, got %s", pTall.Facts(sTall).Focused.ID)
	}

	// Verify last task overflowing bottom scrolls on clamped j (Select{Index: last}).
	sLast := newFakeSnap()
	sLast.flags["ui.tasks_hub_split"] = false
	sLast.records["task"] = []domain.Record{
		rec("task", "l0", map[string]any{"title": "First", "status": "todo", "level": 1}),
		rec("task", "l1", map[string]any{
			"title":    "Last1",
			"body":     "Last1\nLast2\nLast3\nLast4\nLast5\nLast6_END",
			"status":   "todo",
			"level":    2,
			"parentId": "l0",
		}),
	}
	pLast := fullSpec.New()
	pLast.Do(SelectTask(1), sLast)
	renderPage(pLast, sLast, 80, 5) // bodyH=4 -> l1 lines 1..6 overflow by 3
	for step := 1; step <= 3; step++ {
		pLast.Do(page.Select{Index: 1}, sLast) // clamped j at last item
		scrLast := renderPage(pLast, sLast, 80, 5)
		if pLast.Facts(sLast).Extra["scroll"] != fmt.Sprintf("%d", step) {
			t.Fatalf("last-item j step %d: scroll=%s, want %d", step, pLast.Facts(sLast).Extra["scroll"], step)
		}
		if step == 3 && !strings.Contains(scrLast, "Last6_END") {
			t.Fatalf("expected Last6_END visible after sub-scrolling last item:\n%s", scrLast)
		}
	}

	// Verify modal also performs smooth sub-row scrolling without jolting scroll.
	modal := modalSpec.New()
	modal.Do(SelectTask(1), sTall)
	renderPage(modal, sTall, 64, 10) // listAvail=5 -> a1 lines 1..8 overflow
	if modal.Facts(sTall).Extra["scroll"] != "0" {
		t.Fatalf("modal focusing a1 jolted scroll to %s", modal.Facts(sTall).Extra["scroll"])
	}
	modal.Do(page.Select{Index: 2}, sTall)
	renderPage(modal, sTall, 64, 10)
	if modal.Facts(sTall).Focused.ID != "a1" || modal.Facts(sTall).Extra["scroll"] != "1" {
		t.Fatalf("modal j should sub-scroll a1 first: focused=%s scroll=%s", modal.Facts(sTall).Focused.ID, modal.Facts(sTall).Extra["scroll"])
	}
}

func TestRightColumnFullDetailModeAndCompactTree(t *testing.T) {
	fullSpec, _ := Specs()
	p := fullSpec.New()
	s := newFakeSnap()
	s.flags["ui.tasks_hub_split"] = true
	s.flags["ui.tasks_detail_right"] = true

	customBody := strings.Join([]string{
		"Step 1: design schema cleanly.",
		"Step 2: wire single renderer.",
		"Step 3: preserve title and body.",
		"Step 4: verify smooth scrolling.",
		"Step 5: test right detail column.",
		"Step 6: ensure zero truncation.",
		"Step 7: BODY_COMPLETE_END",
	}, "\n")
	autoBody := strings.Join([]string{
		"Automatically compacted long task first line with plenty of context to exceed seventy two chars",
		"Second paragraph detail line A",
		"Third paragraph detail line B",
		"Fourth paragraph detail line C",
		"Fifth paragraph detail line D",
		"Sixth paragraph AUTO_BODY_END",
	}, "\n")
	noBodyTitle := "Task without body still wraps cleanly NOBODY_WRAP_END"

	s.records["task"] = []domain.Record{
		rec("task", "t1", map[string]any{
			"title":    "Ship OAuth",
			"body":     customBody,
			"status":   "in_progress",
			"priority": "p0",
			"level":    1,
		}),
		rec("task", "t2", map[string]any{
			"title":    domain.CompactTaskTitle(autoBody),
			"body":     autoBody,
			"status":   "todo",
			"priority": "p1",
			"level":    1,
		}),
		rec("task", "t3", map[string]any{
			"title":    noBodyTitle,
			"status":   "todo",
			"priority": "p2",
			"level":    1,
		}),
	}

	// Wide split view (140x34 -> left 58 cols, right 82 cols).
	scr := renderPage(p, s, 140, 34)
	leftW := max(36, 140*42/100)
	left := sliceColumns(scr, 0, leftW)
	right := sliceColumns(scr, leftW, 140)

	// Left tree keeps t1 compact (no inline body expansion).
	if !strings.Contains(left, "Ship OAuth") {
		t.Fatalf("left tree missing t1 title:\n%s", left)
	}
	if strings.Contains(left, "BODY_COMPLETE_END") || strings.Contains(left, "Step 2:") {
		t.Fatalf("ui.tasks_detail_right=true must keep left tree compact without expanding body:\n%s", left)
	}
	// Body-less task t3 still wraps completely in the left tree with no ellipsis!
	if !strings.Contains(left, "NOBODY_WRAP_END") {
		t.Fatalf("body-less task must wrap cleanly in left tree:\n%s", left)
	}
	// Right column displays FULL distinct Title AND FULL 7-line Body!
	if !strings.Contains(right, "Ship OAuth") {
		t.Fatalf("right detail column missing full title:\n%s", right)
	}
	if !strings.Contains(right, "Step 1:") || !strings.Contains(right, "BODY_COMPLETE_END") {
		t.Fatalf("right detail column must display full body without 4-line truncation:\n%s", right)
	}

	// Selecting t2 shows full auto-compacted body in right column without duplicating title,
	// while left tree stays compact.
	p.Do(page.Select{Index: 1}, s)
	scr2 := renderPage(p, s, 140, 34)
	left2 := sliceColumns(scr2, 0, leftW)
	right2 := sliceColumns(scr2, leftW, 140)
	if strings.Contains(left2, "AUTO_BODY_END") {
		t.Fatalf("left tree should not expand t2 body in right-detail mode:\n%s", left2)
	}
	if !strings.Contains(right2, "AUTO_BODY_END") {
		t.Fatalf("right detail column must display full t2 body:\n%s", right2)
	}
	if strings.Count(right2, "Automatically compacted") != 1 {
		t.Fatalf("right detail column should not duplicate auto-compacted title:\n%s", right2)
	}

	// Narrow screen (split=false): falls back cleanly to inline focus expansion so body is still readable!
	p.Do(SelectTask(0), s)
	scrNarrow := renderPage(p, s, 70, 26)
	if !strings.Contains(scrNarrow, "Step 1:") || !strings.Contains(scrNarrow, "Step 5:") {
		t.Fatalf("narrow screen (no right column) should fall back to inline expansion:\n%s", scrNarrow)
	}
}

func TestTheWheelScrollsPastTheLastTask(t *testing.T) {
	s := newFakeSnap()
	s.flags = map[string]bool{}
	for i := range 30 {
		s.records["task"] = append(s.records["task"], rec("task", fmt.Sprintf("t%02d", i), map[string]any{"title": "Task", "status": "todo", "level": 1, "order": i}))
	}
	first := map[string]int{"page": 28, "modal": 26} // the margin counts lines, and the page has a blank one between tasks
	full, modal := Specs()
	for name, p := range map[string]page.Page{"page": full.New(), "modal": modal.New()} {
		do := func(in page.Intent) page.Cursor {
			p.Do(in, s)
			p.Do(page.Settle{W: 90, H: 20, Scrolloff: 3}, s)
			return p.Facts(s).Cursor
		}
		s.flags[domain.ScrollPastEndSetting] = true
		do(page.Select{Index: 0})
		do(page.Select{Index: 29})
		if c := do(page.Wheel{Delta: 100}); c.At != 29 || c.ViewTop != first[name] || c.ViewBottom != 29 {
			t.Errorf("%s: past the end the view is %d..%d at %d, want %d..29 at 29", name, c.ViewTop, c.ViewBottom, c.At, first[name])
		}
		if c := do(page.Select{Index: 28}); c.ViewTop != first[name]-1 {
			t.Errorf("%s: a step back shows %d first, want %d", name, c.ViewTop, first[name]-1)
		}
		do(page.Select{Index: 29})
		s.flags[domain.ScrollPastEndSetting] = false
		full := do(page.Wheel{Delta: 100})
		if again := do(page.Wheel{Delta: 100}); full.ViewTop >= 25 || again != full {
			t.Errorf("%s: with the setting off the view is %+v, then %+v", name, full, again)
		}
	}
}
