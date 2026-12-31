// Package board manages keyboard/pointer navigation and web-style multi-column
// card rendering for the Project Show page.
package board

import (
	"slices"
	"strconv"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/project/dirs"
	"ofam.dev/mabuchii/internal/page/project/model"
)

const (
	zoneBody    = 0
	zoneFilters = 1
	zoneDots    = 2
)

type chipSpec = Chip

// Board holds private cursor, filter, grouping, pagination, and scroll state for Project Show.
type Board struct {
	zone       int
	dotIdx     int
	chipIdx    int
	secIdx     int
	itemIdx    int
	onPager    bool
	pagerCol   int
	filterKind string
	groupMode  string
	pages      map[string]int
	scrollY    int
	lastCols   int
	lastBoardH int
}

// New creates an initialized Board with default by-type grouping and page map.
func New() *Board {
	return &Board{groupMode: model.GroupByType, pages: map[string]int{}, lastCols: 2}
}

func (b *Board) ensure() {
	if b.groupMode == "" {
		b.groupMode = model.GroupByType
	}
	if b.pages == nil {
		b.pages = map[string]int{}
	}
	if b.lastCols < 1 {
		b.lastCols = 1
	}
}

func (b *Board) FilterKind() string    { return b.filterKind }
func (b *Board) GroupMode() string     { b.ensure(); return b.groupMode }
func (b *Board) Pages() map[string]int { b.ensure(); return b.pages }
func (b *Board) InStrip() bool         { return b.zone == zoneDots || b.zone == zoneFilters }
func (b *Board) InDots() bool          { return b.zone == zoneDots }
func (b *Board) InFilters() bool       { return b.zone == zoneFilters }
func (b *Board) OnPager() bool         { return b.zone == zoneBody && b.onPager }
func (b *Board) DotIdx() int           { return b.dotIdx }
func (b *Board) ChipIdx() int          { return b.chipIdx }
func (b *Board) SecIdx() int           { return b.secIdx }
func (b *Board) ItemIdx() int          { return b.itemIdx }
func (b *Board) PagerCol() int         { return b.pagerCol }
func (b *Board) ScrollY() int          { return b.scrollY }
func (b *Board) SetLayout(cols, boardH, scrollY int) {
	b.lastCols, b.lastBoardH, b.scrollY = max(1, cols), max(1, boardH), max(0, scrollY)
}

// Chip describes one inline filter or grouping pill in the strip.
type Chip struct {
	isGroup   bool
	id, label string
}

func (c Chip) IsGroup() bool { return c.isGroup }
func (c Chip) ID() string    { return c.id }
func (c Chip) Label() string { return c.label }

// Chips returns the ordered inline filter and grouping pills for snap.
func (b *Board) Chips(snap model.Snapshot) []Chip { return b.chips(snap) }

// EncodePillIndex encodes (secIdx, itemIdx) into one HitZone index.
func EncodePillIndex(secIdx, itemIdx int) int { return encodePillIndex(secIdx, itemIdx) }

func (b *Board) ResetForTab() {
	b.zone, b.secIdx, b.itemIdx, b.onPager, b.pagerCol, b.scrollY = zoneBody, 0, 0, false, 0, 0
}

func (b *Board) ResetForProject() {
	b.ensure()
	b.zone, b.dotIdx, b.chipIdx, b.secIdx, b.itemIdx, b.onPager, b.pagerCol, b.scrollY = zoneBody, 0, 0, 0, 0, false, 0, 0
	b.filterKind, b.groupMode = "", model.GroupByType
	clear(b.pages)
}

func (b *Board) SetFilter(kind string) {
	if b.filterKind == kind {
		b.filterKind = ""
	} else {
		b.filterKind = kind
	}
	clear(b.pages)
	b.secIdx, b.itemIdx, b.onPager, b.scrollY = 0, 0, false, 0
}

func (b *Board) SetGroup(mode string) {
	if mode == "" {
		mode = model.GroupByType
	}
	b.groupMode = mode
	clear(b.pages)
	b.secIdx, b.itemIdx, b.onPager, b.scrollY = 0, 0, false, 0
}

func (b *Board) chips(snap model.Snapshot) []Chip {
	out := []Chip{{id: "", label: "All"}}
	for _, k := range snap.Kinds() {
		out = append(out, Chip{id: k, label: model.ShortKind(k)})
	}
	out = append(out,
		Chip{isGroup: true, id: model.GroupByType, label: "By Type"},
		Chip{isGroup: true, id: model.GroupTimeline, label: "Newest→Oldest"},
		Chip{isGroup: true, id: model.GroupOfficial, label: "Official/Suggested"},
	)
	return out
}

// Clamp keeps all cursor indices valid against snap.
func (b *Board) Clamp(snap model.Snapshot) {
	b.ensure()
	dots := snap.Dots()
	if len(dots) == 0 {
		b.dotIdx = 0
		if b.zone == zoneDots {
			b.zone = zoneFilters
		}
	} else {
		b.dotIdx = max(0, min(b.dotIdx, len(dots)-1))
	}
	ch := b.chips(snap)
	b.chipIdx = max(0, min(b.chipIdx, len(ch)-1))

	secs := snap.Sections()
	if len(secs) == 0 {
		b.secIdx, b.itemIdx, b.onPager = 0, 0, false
		return
	}
	b.secIdx = max(0, min(b.secIdx, len(secs)-1))
	sec := secs[b.secIdx]
	b.pages[sec.ID()] = sec.Page()
	if sec.TotalPages() <= 1 {
		b.onPager = false
	}
	items := sec.PageItems()
	if len(items) == 0 {
		b.itemIdx = 0
	} else {
		b.itemIdx = max(0, min(b.itemIdx, len(items)-1))
	}
}

// FocusedDot returns the focused dot entry when the dots strip has focus.
func (b *Board) FocusedDot(snap model.Snapshot) (model.DotEntry, bool) {
	dots := snap.Dots()
	if b.zone != zoneDots || b.dotIdx < 0 || b.dotIdx >= len(dots) {
		return model.DotEntry{}, false
	}
	return dots[b.dotIdx], true
}

// FocusedItem returns the currently selected pill item in the active section.
func (b *Board) FocusedItem(snap model.Snapshot) (model.Item, bool) {
	secs := snap.Sections()
	if len(secs) == 0 {
		return model.Item{}, false
	}
	si := max(0, min(b.secIdx, len(secs)-1))
	items := secs[si].PageItems()
	if len(items) == 0 {
		return model.Item{}, false
	}
	ii := max(0, min(b.itemIdx, len(items)-1))
	return items[ii], true
}

// FocusedRecord returns the record that Inspector and record actions should target.
func (b *Board) FocusedRecord(snap model.Snapshot) (domain.Record, bool) {
	if dot, ok := b.FocusedDot(snap); ok {
		return dot.Record(), true
	}
	if b.zone == zoneBody && !b.onPager {
		if it, ok := b.FocusedItem(snap); ok {
			return it.Record(), true
		}
	}
	if snap.Project().ID != "" {
		return snap.Project(), true
	}
	return domain.Record{}, false
}

// ApplyFacts populates Facts.Extra and SetAcross for motion routing and Inspector sync.
func (b *Board) ApplyFacts(f *page.Facts, snap model.Snapshot) {
	b.Clamp(snap)
	if f.Extra == nil {
		f.Extra = map[string]string{}
	}
	if b.InDots() {
		f.Extra["inProjDots"], f.Extra["inStrip"] = "true", "true"
		f.SetAcross(b.dotIdx)
	} else if b.InFilters() {
		f.Extra["inFilters"], f.Extra["inStrip"] = "true", "true"
		f.SetAcross(b.chipIdx)
	} else if b.onPager {
		f.Extra["inPager"] = "true"
		f.SetAcross(b.pagerCol)
	} else if b.lastCols > 1 {
		f.Extra["inGrid"] = "true"
		f.SetAcross(b.itemIdx % b.lastCols)
	}
	if it, ok := b.FocusedItem(snap); ok && b.zone == zoneBody && !b.onPager {
		if it.IsDir() {
			f.Extra["focusedDir"] = "true"
		}
		if it.IsOfficial() || it.IsSuggested() {
			f.Extra["focusedContext"] = "true"
		}
		if it.IsDismissed() {
			f.Extra["focusedDismissed"] = "true"
		}
	}
	if b.filterKind != "" {
		f.Extra["filterKind"] = b.filterKind
	}
	f.Extra["groupMode"] = b.GroupMode()
	f.Extra["pageSize"] = strconv.Itoa(snap.PageSize())
}

// Escape returns focus from dots/filters back to the section body, or false if already in body.
func (b *Board) Escape() bool {
	if b.zone == zoneDots || b.zone == zoneFilters {
		b.zone = zoneBody
		return true
	}
	return false
}

// StepPage turns the page of secID (or the active section when secID == "") by delta.
func (b *Board) StepPage(snap model.Snapshot, secID string, delta int) bool {
	b.ensure()
	secs := snap.Sections()
	if len(secs) == 0 || delta == 0 {
		return false
	}
	target := b.secIdx
	if secID != "" {
		if idx := slices.IndexFunc(secs, func(s model.Section) bool { return s.ID() == secID }); idx >= 0 {
			target = idx
		}
	}
	if target < 0 || target >= len(secs) {
		return false
	}
	sec := secs[target]
	tp := sec.TotalPages()
	if tp <= 1 {
		return false
	}
	next := max(0, min(tp-1, sec.Page()+delta))
	if next == sec.Page() {
		return false
	}
	b.pages[sec.ID()] = next
	if target == b.secIdx {
		b.itemIdx = 0
	}
	return true
}

// MoveVert navigates j/k across Dots Strip <-> Inline Filter/Group Chips <-> Multi-Column Pills & Pagers.
func (b *Board) MoveVert(snap model.Snapshot, delta int) {
	b.Clamp(snap)
	if delta == 0 {
		return
	}
	secs := snap.Sections()
	if b.zone == zoneDots {
		if delta > 0 {
			b.zone = zoneFilters
		}
		return
	}
	if b.zone == zoneFilters {
		if delta < 0 {
			if len(snap.Dots()) > 0 {
				b.zone = zoneDots
			}
			return
		}
		if len(secs) > 0 {
			b.zone = zoneBody
		}
		return
	}
	if len(secs) == 0 {
		if delta < 0 {
			b.zone = zoneFilters
		}
		return
	}
	cols := max(1, b.lastCols)
	sec := secs[b.secIdx]
	items := sec.PageItems()
	hasPager := sec.TotalPages() > 1

	if delta > 0 {
		if b.onPager {
			if b.secIdx+1 < len(secs) {
				b.secIdx, b.itemIdx, b.onPager = b.secIdx+1, 0, false
			}
			return
		}
		next := b.itemIdx + cols
		if next < len(items) {
			b.itemIdx = next
			return
		}
		if (b.itemIdx/cols)+1 < (len(items)+cols-1)/cols {
			b.itemIdx = len(items) - 1
			return
		}
		if hasPager {
			b.onPager, b.pagerCol = true, 1
			return
		}
		if b.secIdx+1 < len(secs) {
			b.secIdx, b.itemIdx, b.onPager = b.secIdx+1, 0, false
		}
		return
	}

	// delta < 0
	if b.onPager {
		b.onPager = false
		if len(items) > 0 {
			b.itemIdx = len(items) - 1
		}
		return
	}
	if b.itemIdx >= cols {
		b.itemIdx -= cols
		return
	}
	if b.secIdx > 0 {
		b.secIdx--
		prev := secs[b.secIdx]
		if prev.TotalPages() > 1 {
			b.onPager, b.pagerCol = true, 0
			return
		}
		b.onPager = false
		b.itemIdx = max(0, len(prev.PageItems())-1)
		return
	}
	b.zone = zoneFilters
}

// MoveHoriz steps h/l inside dots, inline filter/group chips, pager controls, or multi-column pill rows.
func (b *Board) MoveHoriz(snap model.Snapshot, step int) bool {
	b.Clamp(snap)
	if step == 0 {
		return false
	}
	switch b.zone {
	case zoneDots:
		n := len(snap.Dots())
		if n == 0 {
			return false
		}
		b.dotIdx = ((b.dotIdx+step)%n + n) % n
		return true
	case zoneFilters:
		n := len(b.chips(snap))
		if n == 0 {
			return false
		}
		b.chipIdx = ((b.chipIdx+step)%n + n) % n
		return true
	}
	secs := snap.Sections()
	if len(secs) == 0 {
		return false
	}
	if b.onPager {
		b.pagerCol = ((b.pagerCol+step)%2 + 2) % 2
		return true
	}
	items := secs[b.secIdx].PageItems()
	if b.lastCols <= 1 || len(items) <= 1 {
		return false
	}
	next := b.itemIdx + step
	if next < 0 || next >= len(items) {
		return false
	}
	b.itemIdx = next
	return true
}

// Activate executes enter/space on the focused dot, filter/group chip, pager button, or pill.
func (b *Board) Activate(snap model.Snapshot) ([]page.Effect, bool) {
	b.Clamp(snap)
	switch b.zone {
	case zoneDots:
		if dot, ok := b.FocusedDot(snap); ok {
			return []page.Effect{page.Open{Ref: dot.Record().Ref()}}, true
		}
		return nil, true
	case zoneFilters:
		ch := b.chips(snap)
		if b.chipIdx >= 0 && b.chipIdx < len(ch) {
			c := ch[b.chipIdx]
			if c.IsGroup() {
				b.SetGroup(c.ID())
			} else {
				b.SetFilter(c.ID())
			}
		}
		return nil, true
	}
	secs := snap.Sections()
	if len(secs) == 0 {
		return nil, false
	}
	if b.onPager {
		delta := 1
		if b.pagerCol == 0 {
			delta = -1
		}
		b.StepPage(snap, secs[b.secIdx].ID(), delta)
		return nil, true
	}
	if it, ok := b.FocusedItem(snap); ok {
		return []page.Effect{page.Open{Ref: it.Record().Ref()}}, true
	}
	return nil, false
}

// Click handles pointer clicks on dots, filter/group chips, pills, pagers, and preview action chips.
func (b *Board) Click(snap model.Snapshot, kind, id string, index int, double bool) ([]page.Effect, bool) {
	b.Clamp(snap)
	switch kind {
	case "proj_dot":
		dots := snap.Dots()
		if index < 0 || index >= len(dots) {
			return nil, true
		}
		already := b.zone == zoneDots && b.dotIdx == index
		b.zone, b.dotIdx = zoneDots, index
		if double || already {
			return []page.Effect{page.Open{Ref: dots[index].Record().Ref()}}, true
		}
		return nil, true
	case "proj_filter":
		b.SetFilter(id)
		return nil, true
	case "proj_group":
		b.SetGroup(id)
		return nil, true
	case "pager_prev":
		b.StepPage(snap, id, -1)
		return nil, true
	case "pager_next":
		b.StepPage(snap, id, 1)
		return nil, true
	case "pill":
		si, ii := decodePillIndex(index)
		secs := snap.Sections()
		if si >= 0 && si < len(secs) {
			items := secs[si].PageItems()
			if ii >= 0 && ii < len(items) {
				b.zone, b.secIdx, b.itemIdx, b.onPager = zoneBody, si, ii, false
				if double {
					return []page.Effect{page.Open{Ref: items[ii].Record().Ref()}}, true
				}
			}
		}
		return nil, true
	case "act_official":
		if it, ok := b.FocusedItem(snap); ok {
			return dirs.ToggleOfficialPatch(snap.Project(), it.Record().Ref()), true
		}
		return nil, true
	case "act_dismiss":
		if it, ok := b.FocusedItem(snap); ok {
			return dirs.DismissContextPatch(snap.Project(), it.Record().Ref()), true
		}
		return nil, true
	case "act_restore":
		if it, ok := b.FocusedItem(snap); ok {
			return dirs.RestoreContextPatch(snap.Project(), it.Record().Ref()), true
		}
		return nil, true
	case "act_dir_toggle":
		if it, ok := b.FocusedItem(snap); ok && it.IsDir() {
			return dirs.TogglePatch(snap.Project(), it.DirPath(), snap.BaseDirs(), snap.SparseDirs()), true
		}
		return nil, true
	case "act_dir_cwd":
		if it, ok := b.FocusedItem(snap); ok && it.IsDir() {
			return dirs.SetCWDPatch(snap.Project(), it.DirPath(), snap.BaseDirs(), snap.SparseDirs()), true
		}
		return nil, true
	case "act_open":
		if it, ok := b.FocusedItem(snap); ok {
			return []page.Effect{page.Open{Ref: it.Record().Ref()}}, true
		}
		return nil, true
	}
	return nil, false
}

func encodePillIndex(secIdx, itemIdx int) int  { return secIdx*10000 + itemIdx }
func decodePillIndex(code int) (sec, item int) { return code / 10000, code % 10000 }
