package sandbox

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/sandbox/audit"
	"ofam.dev/mabuchii/internal/page/sandbox/basekeys"
	"ofam.dev/mabuchii/internal/page/sandbox/keyboxes"
	"ofam.dev/mabuchii/internal/page/sandbox/keyfmt"
	"ofam.dev/mabuchii/internal/page/sandbox/minormodes"
)

func recordByID(s page.Snapshot, kind, id string) (domain.Record, bool) {
	if s == nil || id == "" {
		return domain.Record{}, false
	}
	for rec := range s.Records(kind) {
		if rec.ID == id {
			return rec, true
		}
	}
	return domain.Record{}, false
}

func bindingRecord(s page.Snapshot, b audit.Binding) (domain.Record, bool) {
	return recordByID(s, "binding", b.ID)
}

func (p *Page) attachGridInspector(s page.Snapshot, f *page.Facts, lay keyboxes.GridLayout, at int) {
	pp, ok := lay.FocusedPill(at)
	if !ok {
		f.About = p.aboutEmpty(s, "Key Boxes", keyboxes.FilterLabel(p.gridFilter))
		return
	}
	if b, ok := p.focusedBinding(s); ok {
		if rec, found := bindingRecord(s, b); found {
			f.Focused, f.HasFocused = rec, true
			return
		}
	}
	card := lay.Cards[pp.Pill.CardIdx].Card
	cardLabel := card.Title
	if card.Prefix != "" {
		cardLabel = "Prefix " + card.Prefix
	}
	ev := audit.Simulate(audit.LoadBindings(s), pp.Pill.Key, p.simContext())
	line, tone := cmp.Or(ev.StatusText, "Available key slot"), audit.EvalTone(ev)
	if ev.Winner == nil && len(ev.SubChords) == 0 && pp.Pill.TermReserved == nil {
		line, tone = "Available key slot", "emerald"
	} else if pp.Pill.TermReserved != nil && ev.Winner == nil {
		line, tone = "Terminal-reserved slot", "amber"
	}
	a := &page.About{Title: pp.Pill.Key, Line: line, Color: tone}
	a.Facts = append(a.Facts,
		[2]string{"Box", cardLabel},
		[2]string{"Status", cmp.Or(pp.Pill.Summary, "available")},
		[2]string{"Context", cmp.Or(p.simLabel(), "all")},
		[2]string{"Filter", keyboxes.FilterLabel(p.gridFilter)},
	)
	if pp.Pill.TermReserved != nil {
		a.Facts = append(a.Facts, [2]string{"Terminal", keymap.TermKeyWarningFor(pp.Pill.Key, *pp.Pill.TermReserved)})
	}
	addSandboxKey(a, s, "bind", "enter", "bind key")
	addSandboxKey(a, s, "filter_cycle", "f", "next filter")
	addSandboxKey(a, s, "view_next", "tab", "next view")
	addSandboxKey(a, s, "capture_start", "i", "capture")
	f.About = a
}

func (p *Page) attachListInspector(s page.Snapshot, f *page.Facts) {
	if p.capturing || p.activeView(s) == 0 {
		p.attachCaptureInspector(s, f)
		return
	}
	switch p.activeView(s) {
	case 1:
		sl, ok := p.selectedSlot(s)
		if !ok {
			f.About = p.aboutEmpty(s, "Key Boxes", listFilters[p.filter%len(listFilters)].Label)
			return
		}
		if b, found := p.focusedBinding(s); found {
			if rec, ok := bindingRecord(s, b); ok {
				f.Focused, f.HasFocused = rec, true
				return
			}
		}
		f.About = p.aboutSlot(sl, s)
	case 2:
		act, ok := p.selectedAction(s)
		if !ok {
			f.About = p.aboutEmpty(s, "Actions", listFilters[p.filter%len(listFilters)].Label)
			return
		}
		if b, found := p.focusedBinding(s); found {
			if rec, ok := bindingRecord(s, b); ok {
				f.Focused, f.HasFocused = rec, true
				return
			}
		}
		f.About = p.aboutAction(act, s)
	case 3:
		r, ok := p.selectedBase(s)
		if !ok {
			f.About = p.aboutEmpty(s, "Base Bindings", listFilters[p.filter%len(listFilters)].Label)
			return
		}
		if b, found := p.focusedBinding(s); found {
			if rec, ok := bindingRecord(s, b); ok {
				f.Focused, f.HasFocused = rec, true
				return
			}
		}
		f.About = p.aboutBase(r, s)
	case 4:
		r, ok := p.selectedMinor(s)
		if !ok {
			f.About = p.aboutEmpty(s, "Minor Modes", listFilters[p.filter%len(listFilters)].Label)
			return
		}
		if r.Kind == "mode" {
			if rec, found := recordByID(s, "mode", r.Mode); found {
				f.Focused, f.HasFocused = rec, true
				return
			}
			f.About = p.aboutMinor(r, s)
			return
		}
		if len(r.Bindings) > 0 {
			if rec, ok := bindingRecord(s, r.Bindings[0]); ok {
				f.Focused, f.HasFocused = rec, true
				return
			}
		}
		f.About = p.aboutMinor(r, s)
	}
}

func (p *Page) attachCaptureInspector(s page.Snapshot, f *page.Facts) {
	ent, ok := p.selectedEntry()
	if !ok {
		line, tone := "No captured keys yet", "muted"
		if p.capturing {
			line, tone = "Capturing live keypresses", "emerald"
		}
		a := &page.About{Title: "Key Capture", Line: line, Color: tone}
		a.Facts = append(a.Facts, [2]string{"History", fmt.Sprintf("0 / %d", maxHistory)})
		a.Facts = append(a.Facts, [2]string{"Context", cmp.Or(p.simLabel(), "all")})
		if p.capturing {
			a.Facts = append(a.Facts, [2]string{"Exit", "Press esc twice to return to browse"})
		} else {
			addSandboxKey(a, s, "capture_start", "i", "start capture")
			addSandboxKey(a, s, "view_next", "tab", "next view")
		}
		f.About = a
		return
	}
	if !p.capturing {
		if b, found := p.focusedBinding(s); found {
			if rec, ok := bindingRecord(s, b); ok {
				f.Focused, f.HasFocused = rec, true
				return
			}
		}
	}
	ev := ent.ev
	sim := audit.Simulate(audit.LoadBindings(s), ev.Name, p.simContext())
	line, tone := cmp.Or(sim.StatusText, "Unbound key"), audit.EvalTone(sim)
	if sim.Winner == nil && len(sim.SubChords) == 0 {
		line, tone = "Unbound key", "emerald"
	}
	a := &page.About{Title: ev.Name, Line: line, Color: tone}
	a.Facts = append(a.Facts, [2]string{"Captured", ent.at.Format("15:04:05.000")})
	if hex := FormatHex(ev.Raw); hex != "" {
		a.Facts = append(a.Facts, [2]string{"Raw hex", hex})
	}
	if ev.Rune != 0 {
		a.Facts = append(a.Facts, [2]string{"Rune", FormatRune(ev.Rune)})
	}
	if ev.IsMouse {
		a.Facts = append(a.Facts, [2]string{"Mouse", FormatMouse(ev)})
	}
	a.Facts = append(a.Facts, [2]string{"Context", cmp.Or(p.simLabel(), "all")})
	if ms := keyfmt.MatchBindings(s, ev.Name); len(ms) > 0 {
		a.Facts = append(a.Facts, [2]string{"Matches", strconv.Itoa(len(ms))})
	}
	if res, ok := keymap.CheckTermKey(ev.Name, reservedTermKeys(s)); ok {
		a.Facts = append(a.Facts, [2]string{"Terminal", keymap.TermKeyWarningFor(ev.Name, res)})
	}
	if !p.capturing {
		addSandboxKey(a, s, "bind", "enter", "bind key")
		addSandboxKey(a, s, "clear", "x", "clear history")
		addSandboxKey(a, s, "capture_start", "i", "capture")
	}
	f.About = a
}

func (p *Page) aboutSlot(sl audit.Slot, s page.Snapshot) *page.About {
	ev := audit.Simulate(audit.LoadBindings(s), sl.Key, p.simContext())
	line, tone := cmp.Or(ev.StatusText, "Available key slot"), audit.EvalTone(ev)
	if len(sl.Matches) == 0 && len(ev.SubChords) == 0 {
		line, tone = "Available key slot", "emerald"
	}
	a := &page.About{Title: sl.Key, Line: line, Color: tone}
	a.Facts = append(a.Facts,
		[2]string{"Summary", cmp.Or(sl.Summary, "available")},
		[2]string{"Context", cmp.Or(p.simLabel(), "all")},
	)
	if sl.SubChords > 0 {
		a.Facts = append(a.Facts, [2]string{"Sub-chords", strconv.Itoa(sl.SubChords)})
	}
	if res, ok := keymap.CheckTermKey(sl.Key, reservedTermKeys(s)); ok {
		a.Facts = append(a.Facts, [2]string{"Terminal", keymap.TermKeyWarningFor(sl.Key, res)})
	}
	addSandboxKey(a, s, "bind", "enter", "bind key")
	addSandboxKey(a, s, "filter_cycle", "f", "next filter")
	addSandboxKey(a, s, "view_next", "tab", "next view")
	return a
}

func (p *Page) aboutAction(act audit.ActionRow, s page.Snapshot) *page.About {
	line, tone := "Unbound action", "amber"
	if act.Bound {
		line, tone = "Bound to "+strings.Join(act.Keys, ", "), "emerald"
	}
	a := &page.About{Title: cmp.Or(act.Title, act.ID), Line: line, Color: tone}
	fact := func(name, val string) {
		if val != "" {
			a.Facts = append(a.Facts, [2]string{name, val})
		}
	}
	fact("Action", act.ID)
	fact("Noun", act.Noun)
	fact("Mode", cmp.Or(act.Mode, "normal"))
	fact("When", act.When)
	fact("About", act.Description)
	addSandboxKey(a, s, "bind", "enter", "bind action")
	addSandboxKey(a, s, "filter_cycle", "f", "next filter")
	addSandboxKey(a, s, "view_next", "tab", "next view")
	return a
}

func (p *Page) aboutBase(r basekeys.Row, s page.Snapshot) *page.About {
	line, tone := "Available base key", "emerald"
	if len(r.AllMatches) > 0 {
		line, tone = fmt.Sprintf("%d binding(s)", len(r.AllMatches)), "cyan"
	}
	a := &page.About{Title: r.Key, Line: line, Color: tone}
	a.Facts = append(a.Facts,
		[2]string{"Bucket", r.Bucket},
		[2]string{"Context", cmp.Or(p.simLabel(), "all")},
	)
	if res, ok := keymap.CheckTermKey(r.Key, reservedTermKeys(s)); ok {
		a.Facts = append(a.Facts, [2]string{"Terminal", keymap.TermKeyWarningFor(r.Key, res)})
	}
	addSandboxKey(a, s, "bind", "enter", "bind key")
	addSandboxKey(a, s, "filter_cycle", "f", "next filter")
	addSandboxKey(a, s, "view_next", "tab", "next view")
	return a
}

func (p *Page) aboutMinor(r minormodes.Row, s page.Snapshot) *page.About {
	title := cmp.Or(r.Key, r.Mode, "Minor Mode")
	line, tone := "Minor mode entry", "cyan"
	if r.Kind == "mode" {
		title = cmp.Or(r.Mode, title)
		line = fmt.Sprintf("%d bindings", len(r.Bindings))
	}
	a := &page.About{Title: title, Line: line, Color: tone}
	if r.Mode != "" {
		a.Facts = append(a.Facts, [2]string{"Mode", r.Mode})
	}
	a.Facts = append(a.Facts, [2]string{"Bindings", strconv.Itoa(len(r.Bindings))})
	a.Facts = append(a.Facts, [2]string{"Context", cmp.Or(p.simLabel(), "all")})
	addSandboxKey(a, s, "bind", "enter", "inspect or bind")
	addSandboxKey(a, s, "view_next", "tab", "next view")
	return a
}

func (p *Page) aboutEmpty(s page.Snapshot, viewName, filterLabel string) *page.About {
	line := "No matching items"
	if p.inKeyboxGrid(s) && p.gridFilter == keyboxes.FilterClashes {
		line = "Zero clashes or prefix occlusions"
	}
	a := &page.About{Title: "Sandbox · " + viewName, Line: line, Color: "muted"}
	a.Facts = append(a.Facts, [2]string{"Filter", filterLabel})
	if q := queryOf(s); q != "" {
		a.Facts = append(a.Facts, [2]string{"Search", q})
	}
	a.Facts = append(a.Facts, [2]string{"Context", cmp.Or(p.simLabel(), "all")})
	addSandboxKey(a, s, "filter_cycle", "f", "next filter")
	addSandboxKey(a, s, "view_next", "tab", "next view")
	return a
}

func addSandboxKey(a *page.About, s page.Snapshot, cmd, fallback, label string) {
	if k := page.CommandKey(s, "sandbox", cmd, 0, fallback); k != "" {
		a.Keys = append(a.Keys, [2]string{k, label})
	}
}
