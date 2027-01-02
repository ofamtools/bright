// Package panestage provides the shared nested-rail focus controller and declarative
// Focus Stage panels (Overview, Artifacts, empty Live notice) reused by Agents and By Pane.
package panestage

import (
	"path/filepath"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/panenav"
	"ofam.dev/mabuchii/internal/render"
)

const (
	FocusNav    = "nav"
	FocusTabBar = "tabbar"
	FocusStage  = "stage"
)

// RailHider is an optional Snapshot capability: true while the shell is showing the Level 0
// main pages rail in the single left rail slot, so Level 1 hides its own pane rail.
type RailHider interface{ HideNestedRail() bool }

// HideRail reports whether s asks the page to suppress its Level 1 pane rail.
func HideRail(s page.Snapshot) bool {
	h, ok := s.(RailHider)
	return ok && h.HideNestedRail()
}

// Shell owns the shared nested left-rail and Focus Stage state machine for Agents and By Pane.
type Shell struct {
	chrome      *panenav.Chrome
	overHost    *declarative.Host
	artHost     *declarative.Host
	msgHost     *declarative.Host
	overRead    func() declarative.Reading
	artRead     func() declarative.Reading
	msgRead     func() declarative.Reading
	seq         int
	focus       string
	navKey      string
	navIndex    int
	paneID      string
	stageTab    string
	defaultTab  string
	tabIDs      []string
	overScroll  int
	artIdx      int
	initialized bool
}

// New constructs a Shell with the ordered stage tab IDs (the first is the default tab).
func New(tabIDs ...string) *Shell {
	def := ""
	if len(tabIDs) > 0 {
		def = tabIDs[0]
	}
	s := &Shell{
		chrome:     panenav.NewChrome(),
		focus:      FocusNav,
		navIndex:   -1,
		stageTab:   def,
		defaultTab: def,
		tabIDs:     slices.Clone(tabIDs),
	}
	s.initHosts()
	return s
}

func (s *Shell) Focus() string       { return s.focus }
func (s *Shell) SetFocus(f string)   { s.focus = f }
func (s *Shell) NavKey() string      { return s.navKey }
func (s *Shell) SetNavKey(k string)  { s.navKey = k }
func (s *Shell) PaneID() string      { return s.paneID }
func (s *Shell) SetPaneID(id string) { s.paneID = id }
func (s *Shell) OverScroll() int     { return s.overScroll }
func (s *Shell) ResetOverScroll()    { s.overScroll = 0 }
func (s *Shell) ArtIdx() int         { return s.artIdx }
func (s *Shell) SetArtIdx(i int)     { s.artIdx = max(0, i) }
func (s *Shell) Initialized() bool   { return s.initialized }
func (s *Shell) MarkInitialized()    { s.initialized = true }

// SetTabs updates the available stage tab IDs (the first becomes the default).
// If the active tab is no longer in tabIDs, it switches to the new default tab.
func (s *Shell) SetTabs(tabIDs ...string) {
	if slices.Equal(s.tabIDs, tabIDs) {
		return
	}
	s.tabIDs = slices.Clone(tabIDs)
	if len(s.tabIDs) > 0 {
		s.defaultTab = s.tabIDs[0]
	} else {
		s.defaultTab = ""
	}
	if !slices.Contains(s.tabIDs, s.stageTab) {
		s.stageTab = s.defaultTab
	}
}

// Tab returns the active stage tab ID, falling back to the default tab.
func (s *Shell) Tab() string {
	if slices.Contains(s.tabIDs, s.stageTab) {
		return s.stageTab
	}
	return s.defaultTab
}

// SetTab activates id if it is a known tab for this shell.
func (s *Shell) SetTab(id string) bool {
	if !slices.Contains(s.tabIDs, id) {
		return false
	}
	s.stageTab = id
	return true
}

// TabCount returns the number of stage tabs currently configured on this shell.
func (s *Shell) TabCount() int { return len(s.tabIDs) }

// IsPureShellPane reports whether rec is an interactive shell/terminal pane
// without any agent harness, agent session metadata, or agent turns.
// Queued inter-pane messages do not convert a shell pane into an agent pane.
func IsPureShellPane(rec domain.Record, turns []domain.Record) bool {
	h := strings.TrimSpace(rec.StringProp("harness"))
	shellHarness := domain.IsShellHarness(h)
	if !shellHarness && h == "" {
		if fields := strings.Fields(rec.StringProp("command")); len(fields) > 0 {
			shellHarness = domain.IsShellHarness(filepath.Base(fields[0]))
		}
	}
	if !shellHarness {
		return false
	}
	for _, prop := range []string{"agent", "model", "profileId", "sessionId", "transcriptPath"} {
		v := strings.TrimSpace(rec.StringProp(prop))
		if v == "" || (prop == "model" && strings.EqualFold(v, "local")) {
			continue
		}
		return false
	}
	for _, tr := range turns {
		if !domain.IsShellHarness(tr.StringProp("harness")) {
			return false
		}
	}
	return true
}

// TabIndex returns the index of the active tab in tabIDs.
func (s *Shell) TabIndex() int {
	if i := slices.Index(s.tabIDs, s.Tab()); i >= 0 {
		return i
	}
	return 0
}

// StepTab cycles the active tab by delta (wrapping around).
func (s *Shell) StepTab(delta int) string {
	if len(s.tabIDs) == 0 {
		return ""
	}
	i := (s.TabIndex() + delta) % len(s.tabIDs)
	if i < 0 {
		i += len(s.tabIDs)
	}
	s.stageTab = s.tabIDs[i]
	return s.stageTab
}

// StepTabBar moves across tabs while focus is in the tab bar; stepping left past tab 0
// crosses focus back into the nested left rail and returns crossedLeft=true.
func (s *Shell) StepTabBar(delta int) (crossedLeft bool) {
	i := s.TabIndex()
	if delta < 0 && i == 0 {
		s.focus = FocusNav
		return true
	}
	next := max(0, min(i+delta, len(s.tabIDs)-1))
	if next < len(s.tabIDs) {
		s.stageTab = s.tabIDs[next]
	}
	return false
}

// ScrollOver adjusts the overview scroll offset clamped at 0.
func (s *Shell) ScrollOver(delta int) { s.overScroll = max(0, s.overScroll+delta) }

// preferLivePaneIndex chooses the best initial or fallback pane row, preferring active working
// panes, then needs-you panes, then any other live pane before falling back to closed panes.
func preferLivePaneIndex(list panenav.List) int {
	for _, want := range []func(panenav.Item) bool{
		func(it panenav.Item) bool {
			return it.Section != panenav.SecUnread && !it.IsPage() && it.State == panenav.StateWorking
		},
		func(it panenav.Item) bool {
			return it.Section != panenav.SecUnread && !it.IsPage() && it.State == panenav.StateNeedsYou
		},
		func(it panenav.Item) bool {
			return it.Section != panenav.SecUnread && !it.IsPage() && it.State != panenav.StateClosed
		},
		func(it panenav.Item) bool {
			return it.Section != panenav.SecUnread && !it.IsPage()
		},
	} {
		if i := slices.IndexFunc(list.Items, want); i >= 0 {
			return i
		}
	}
	return 0
}

func hasLivePane(list panenav.List) bool {
	return slices.ContainsFunc(list.Items, func(it panenav.Item) bool {
		return it.Section != panenav.SecUnread && !it.IsPage() && it.State != panenav.StateClosed
	})
}

// Sync reconciles navKey and paneID against list and returns the current row index (-1 if empty).
func (s *Shell) Sync(list panenav.List) int {
	if len(list.Items) == 0 {
		s.navKey, s.paneID, s.navIndex = "", "", -1
		return -1
	}
	if i := list.RowOfKey(s.navKey); i >= 0 {
		s.navIndex = i
		if it := list.Items[i]; !it.IsPage() {
			s.paneID = it.PaneID
		}
		return i
	}
	if i := list.RowOfPane(s.paneID); i >= 0 {
		// If a previously live pane moved to CLOSED while live panes exist, jump to a live pane
		// rather than stranding the user on a dead closed row.
		if list.Items[i].State == panenav.StateClosed && hasLivePane(list) {
			j := preferLivePaneIndex(list)
			s.navKey, s.paneID, s.navIndex = list.Items[j].Key, list.Items[j].PaneID, j
			return j
		}
		s.navKey, s.navIndex = list.Items[i].Key, i
		return i
	}
	// A removed pane leaves the cursor on its successor, or the last row.
	if s.navIndex >= 0 && s.navKey != "" {
		s.SelectIndex(s.navIndex, list)
		return s.navIndex
	}
	// Initial selection skips the unread shortcut and prefers active/live panes over closed ones.
	i := preferLivePaneIndex(list)
	s.navKey, s.paneID, s.navIndex = list.Items[i].Key, list.Items[i].PaneID, i
	return i
}

// SelectIndex focuses rail row idx and updates navKey/paneID (resetting stage scroll when pane changes).
func (s *Shell) SelectIndex(idx int, list panenav.List) (panenav.Item, bool) {
	if len(list.Items) == 0 {
		return panenav.Item{}, false
	}
	idx = max(0, min(idx, len(list.Items)-1))
	it := list.Items[idx]
	s.navKey, s.navIndex = it.Key, idx
	if !it.IsPage() && it.PaneID != s.paneID {
		s.paneID = it.PaneID
		s.overScroll = 0
		s.artIdx = 0
	}
	return it, true
}

// SelectPane selects the rail row for paneID if present.
func (s *Shell) SelectPane(paneID string, list panenav.List) bool {
	if i := list.RowOfPane(paneID); i >= 0 {
		s.SelectIndex(i, list)
		return true
	}
	return false
}

// SelectedItem returns the currently highlighted item in list.
func (s *Shell) SelectedItem(list panenav.List) (panenav.Item, bool) {
	if i := list.RowOfKey(s.navKey); i >= 0 {
		return list.Items[i], true
	}
	return panenav.Item{}, false
}

// Split divides area into left rail and right stage rects.
func Split(area render.Rect, zoomed bool) (rail, stage render.Rect, hasRail bool) {
	rw := panenav.RailWidth(area.W)
	if zoomed || rw == 0 {
		return render.Rect{}, area, false
	}
	rail = render.Rect{X: area.X, Y: area.Y, W: rw, H: area.H}
	stage = render.Rect{X: area.X + rw, Y: area.Y, W: area.W - rw, H: area.H}
	return rail, stage, true
}

// HandleClick handles shared clicks on nav_back, nav_pane, nav_page, and stage_tab.
func (s *Shell) HandleClick(in page.Click, list panenav.List) (effects []page.Effect, handled, enterStage bool) {
	switch in.Kind {
	case "nav_back":
		return []page.Effect{page.FocusNav{}}, true, false
	case "nav_page":
		if in.ID != "" {
			return []page.Effect{page.GoTo{Page: in.ID}}, true, false
		}
		return nil, true, false
	case "nav_pane":
		s.focus = FocusNav
		if i := list.RowOfKey(in.ID); i >= 0 {
			s.SelectIndex(i, list)
		} else if in.Index >= 0 {
			s.SelectIndex(in.Index, list)
		}
		if in.Double {
			s.focus = FocusStage
			return nil, true, true
		}
		return nil, true, false
	case "stage_tab":
		if s.SetTab(in.ID) {
			s.focus = FocusStage
			return nil, true, true
		}
		return nil, true, false
	}
	return nil, false, false
}

// DrawChrome draws the nested left rail (when visible) and Focus Stage header, returning the body rect.
func (s *Shell) DrawChrome(c page.Canvas, snap page.Snapshot, list panenav.List, title string, stablePanes bool, hdr panenav.StageHeader, zoomed bool) (body render.Rect, hasRail bool) {
	rail, stage, showRail := Split(c.Area, zoomed)
	if showRail {
		rc := c
		rc.Area = rail
		rc.Live = c.Live && s.focus == FocusNav
		selTitle := ""
		if it, ok := list.PaneItem(s.paneID); ok {
			selTitle = it.Title
		}
		s.chrome.DrawRail(rc, snap, list, panenav.RailConfig{
			Title: title, SelectedTitle: selTitle, SelectedKey: s.navKey, ActivePaneID: s.paneID,
			StablePanes: stablePanes, Focused: s.focus == FocusNav, Live: c.Live, Now: snap.Now(),
		})
	}
	sc := c
	sc.Area = stage
	sc.Live = c.Live && s.focus != FocusNav
	hdr.ActiveTab = s.Tab()
	hdr.FocusedTabIdx = s.TabIndex()
	hdr.TabBarFocused = s.focus == FocusTabBar
	hdr.StageFocused = s.focus == FocusStage
	hdr.Live = c.Live
	return s.chrome.DrawStageHeader(sc, snap, hdr), showRail
}
