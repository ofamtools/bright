package bypane

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/panenav"
	"ofam.dev/mabuchii/internal/page/panestage"
	"ofam.dev/mabuchii/internal/render"
)

const sideTabBar, tabOverview, tabLive, tabArtifacts = "tabbar", "overview", "live", "artifacts"

func nestedColumns(w int, hideRail bool) layout {
	if !hideRail {
		if rw := panenav.RailWidth(w); rw > 0 {
			return layout{listW: rw, x: rw + 2, w: max(1, w-rw-3)}
		}
	}
	return layout{single: true, listW: w, x: 2, w: max(1, w-3)}
}

func (p *Page) contentW() int {
	if p.nestedOn {
		return nestedColumns(p.lastW, p.hideRail).w
	}
	return columns(p.lastW).w
}

func (p *Page) activeStageTab() string { return p.shell.Tab() }

func (p *Page) simplifyTabs(s page.Snapshot) bool {
	return s == nil || s.Flag(domain.ByPaneSimplifyTabsSetting, true)
}

// isPureShellPane reports whether the selected pane is an interactive shell/terminal pane
// without any agent harness, agent session metadata, or agent turns/messages.
func (p *Page) isPureShellPane() bool {
	if !p.det.known() {
		return false
	}
	rec := p.det.pane().rec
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
		if strings.TrimSpace(rec.StringProp(prop)) != "" {
			return false
		}
	}
	if p.data.paneHasMessage(rec.ID) {
		return false
	}
	for _, tr := range p.data.paneTurns(rec.ID) {
		if !domain.IsShellHarness(tr.StringProp("harness")) {
			return false
		}
	}
	return true
}

func (p *Page) stageTabDefs(s page.Snapshot, artCount int) ([]string, []panenav.Tab) {
	if !p.simplifyTabs(s) {
		return []string{tabOverview, tabLive, tabArtifacts}, []panenav.Tab{
			{ID: tabOverview, Label: "Overview"},
			{ID: tabLive, Label: "Live", Dot: true},
			{ID: tabArtifacts, Label: "Artifacts", Count: artCount},
		}
	}
	if p.isPureShellPane() {
		return []string{tabLive}, []panenav.Tab{{ID: tabLive, Label: "Live", Dot: true}}
	}
	return []string{tabOverview}, []panenav.Tab{{ID: tabOverview, Label: "Overview"}}
}

func (p *Page) syncStageTabs(s page.Snapshot) {
	ids, _ := p.stageTabDefs(s, 0)
	p.shell.SetTabs(ids...)
	if p.shell.Tab() == tabLive && p.side == sideContent {
		p.side = sideTerminal
	} else if p.shell.Tab() != tabLive && p.side == sideTerminal && !p.drawerVisible() {
		p.side, p.stop = sideContent, stopTalk
	}
}

func (p *Page) enterStage() {
	if !p.det.known() {
		return
	}
	p.shell.SetFocus(panestage.FocusStage)
	switch tab := p.shell.Tab(); {
	case tab == tabLive || tab == tabOverview && p.drawerVisible() && p.drawerZoom:
		p.side = sideTerminal
	case tab == tabArtifacts:
		p.side = sideContent
	default:
		p.side, p.stop = sideContent, stopTalk
	}
}

// leaveHiddenRail keeps the focus out of the page's own list of panes while the unified left
// rail shows them. A step to the left from the stage goes on into that rail, and everything
// else that ends on the hidden list ends in the stage.
func (p *Page) leaveHiddenRail(before string, in page.Intent) []page.Effect {
	if p.side != sidePanes || !p.det.known() {
		return nil
	}
	if col, ok := in.(page.Column); ok && col.Step < 0 && before != sidePanes {
		p.side = before
		return []page.Effect{page.FocusNav{}}
	}
	if cmd, ok := in.(page.Command); ok && cmd.Name == "column" && cmd.N < 0 && before != sidePanes {
		p.side = before
		return []page.Effect{page.FocusNav{}}
	}
	p.enterStage()
	return nil
}

func (p *Page) navList(s page.Snapshot) panenav.List {
	if s == nil {
		return panenav.List{}
	}
	everywhere := !page.UnifiedSideNav(s) // the unified left rail has the pages itself, and nobody sees them here
	key := p.stamp
	if v := versionOf(s, "pane", "decision", "question", "turn", "setting", "scope"); v != "" {
		_, livePart, _ := strings.Cut(p.stamp, "|")
		key = fmt.Sprintf("%s|%t|%t|%t|%q|%s|%s", v, p.data.stable(), s.Flag(panenav.StableSortSetting, true), s.Flag("ui.scope_enabled", true), s.Search(), s.FilterMode("*").ID, livePart)
		if page.NewActivePanes(s).Only() {
			key += s.Now().Format(" 15:04")
		}
	}
	if key != "" {
		key = fmt.Sprintf("%s|%t|%v", key, everywhere, p.pal)
	}
	return kept(p.sorted, "panenav", key, func() panenav.List {
		return panenav.Build(s, panenav.Options{IncludeClosed: true, IncludePages: everywhere, StablePanes: p.data.stable(), CurrentPageID: "by_pane"}, p.pal)
	})
}

func (p *Page) syncNestedAfterRefresh(s page.Snapshot) {
	nav := p.navList(s)
	p.shell.SetNavKey(cmp.Or(p.shell.NavKey(), p.rowKey))
	p.shell.SetPaneID(p.paneID)
	if i := p.shell.Sync(nav); i >= 0 {
		p.applyNav(nav.Items[i], s)
	}
	p.syncStageTabs(s)
	p.artifacts(s)
}

func (p *Page) applyNav(it panenav.Item, s page.Snapshot) {
	if it.IsPage() {
		return
	}
	p.rowKey = it.Key
	p.host.Focus(it.Key)
	if it.PaneID != p.paneID {
		p.moveTo(it.PaneID)
	}
	if i := cmp.Or(p.data.rowOfKey(it.Key)+1, p.data.rowOf(it.PaneID)+1) - 1; i >= 0 {
		p.det = p.data.detail(s, p.data.panes()[i])
		p.syncStageTabs(s)
		return
	}
	row := p.data.row(s, it.Record, it.Record.StringProp("taskId"))
	row.open, row.state = it.Open, int(it.State)
	p.det = p.data.detail(s, row)
	p.syncStageTabs(s)
}

func (p *Page) applySelected(nav panenav.List, s page.Snapshot) {
	if it, ok := p.shell.SelectedItem(nav); ok {
		p.applyNav(it, s)
	}
}

func (p *Page) selectNavIndex(idx int, nav panenav.List, s page.Snapshot) {
	if it, ok := p.shell.SelectIndex(idx, nav); ok {
		p.applyNav(it, s)
	}
}

func (p *Page) artifacts(s page.Snapshot) []domain.Record {
	if s == nil || !p.det.known() {
		return nil
	}
	key := cmp.Or(versionOf(s, "document", "pr", "service", "decision", "question"), p.stamp)
	if key != "" {
		key += "|" + p.paneID + "|" + p.det.taskKey()
	}
	return kept(p.sorted, "arts", key, func() []domain.Record {
		return panestage.Artifacts(s, p.det.pane().rec, p.det.taskKey())
	})
}

func (p *Page) openArtifact(s page.Snapshot) []page.Effect {
	arts := p.artifacts(s)
	if len(arts) == 0 {
		return nil
	}
	rec := arts[min(p.shell.ArtIdx(), len(arts)-1)]
	return []page.Effect{page.Open{Ref: rec.Ref()}}
}

func (p *Page) nestedFacts(s page.Snapshot, f page.Facts) page.Facts {
	f.Extra["nested"], f.Guards["nested"], f.Cursor = "true", "true", page.Cursor{}
	if p.side == sidePanes {
		nav := p.navList(s)
		row := nav.RowOfKey(p.shell.NavKey())
		f.Cursor = page.Cursor{At: max(0, row), Size: len(nav.Items), Chrome: 4, RowHeight: 1}
		if row >= 0 && nav.Items[row].IsPage() {
			title := nav.Items[row].Title
			f.Focused, f.HasFocused, f.About = domain.Record{}, false, &page.About{Title: title, Line: "Jump to " + title + " page", Color: "cyan"}
		}
	} else if p.side == sideContent && p.shell.Tab() == tabArtifacts {
		if arts := p.artifacts(s); len(arts) > 0 {
			idx := min(p.shell.ArtIdx(), len(arts)-1)
			f.Focused, f.HasFocused, f.Cursor = arts[idx], true, page.Cursor{At: idx, Size: len(arts), Chrome: 4, RowHeight: 1}
		}
	}
	return f
}

func (p *Page) nestedDo(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	if !p.nestedOn {
		return nil, false
	}
	onArts := p.side == sideContent && p.shell.Tab() == tabArtifacts
	setArt := func(idx int) {
		if arts := p.artifacts(s); len(arts) > 0 {
			p.shell.SetArtIdx(min(idx, len(arts)-1))
		}
	}
	switch in := in.(type) {
	case page.SideNavSelect:
		nav := p.navList(s)
		idx := nav.RowOfKey(in.ID)
		if idx < 0 {
			idx = nav.RowOfPane(in.ID)
		}
		if idx >= 0 {
			p.selectNavIndex(idx, nav, s)
		}
		if !in.Preview {
			p.enterStage()
		}
		return nil, true
	case page.Select:
		p.message = ""
		if p.side == sidePanes {
			p.selectNavIndex(in.Index, p.navList(s), s)
			return nil, true
		}
		if onArts {
			setArt(in.Index)
			return nil, true
		}
	case page.Column:
		switch {
		case p.side == sidePanes && in.Step < 0:
			return []page.Effect{page.FocusNav{}}, true
		case p.side == sidePanes && in.Step > 0:
			if it, ok := p.shell.SelectedItem(p.navList(s)); ok && it.IsPage() {
				return []page.Effect{page.GoTo{Page: it.PageID}}, true
			}
			p.enterStage()
			if s != nil && s.Flag(domain.ViewAutoReadSetting, true) {
				return page.PaneReadEffects(s, p.paneID), true
			}
		case p.side == sideTabBar:
			if p.shell.StepTabBar(in.Step) {
				if page.UnifiedSideNav(s) {
					return []page.Effect{page.FocusNav{}}, true
				}
				p.side = sidePanes
			}
		case p.side == sideTerminal && in.Step < 0, onArts && in.Step < 0:
			if page.UnifiedSideNav(s) {
				return []page.Effect{page.FocusNav{}}, true
			}
			p.side = sidePanes
		case onArts:
		default:
			return nil, false
		}
		return nil, true
	case page.Window:
		if !in.Vertical && in.Step < 0 && page.UnifiedSideNav(s) {
			return []page.Effect{page.FocusNav{}}, true
		}
		if !in.Vertical && (p.side == sidePanes || p.side == sideTabBar && in.Step < 0) {
			return p.nestedDo(page.Column{Step: in.Step}, s)
		}
	case page.Wheel:
		if in.Kind == "nav_pane" || in.Kind == "nav_page" {
			nav := p.navList(s)
			p.selectNavIndex(max(0, nav.RowOfKey(p.shell.NavKey()))+in.Delta, nav, s)
			return nil, true
		}
		if in.Kind == "artifact" {
			setArt(p.shell.ArtIdx() + in.Delta)
			return nil, true
		}
	case page.Click:
		if in.Kind == "artifact" {
			p.side = sideContent
			p.shell.SetTab(tabArtifacts)
			setArt(in.Index)
			if in.Double {
				return p.openArtifact(s), true
			}
			return nil, true
		}
		nav := p.navList(s)
		if eff, handled, enter := p.shell.HandleClick(in, nav); handled {
			if in.Kind == "nav_pane" {
				p.side = sidePanes
				p.applySelected(nav, s)
				if s != nil && s.Flag(domain.ViewAutoReadSetting, true) {
					eff = append(eff, page.PaneReadEffects(s, p.paneID)...)
				}
			}
			if enter {
				p.enterStage()
			}
			if in.Kind == "stage_tab" && p.activeStageTab() == tabLive && s != nil && s.Flag(domain.LivePaneAutoReadSetting, true) {
				eff = append(eff, page.PaneReadEffects(s, p.paneID)...)
			}
			return eff, true
		}
	case page.Command:
		switch in.Name {
		case "nested_nav_focus":
			p.side = sidePanes
			p.shell.SetFocus(panestage.FocusNav)
			return nil, true
		case "focus_nav":
			return []page.Effect{page.FocusNav{}}, true
		case "panes":
			if p.nestedOn && page.UnifiedSideNav(s) {
				return []page.Effect{page.FocusNav{}}, true
			}
		case "esc":
			switch {
			case p.talkZoom:
				p.talkZoom = false
				p.side = sideContent
				return nil, true
			case p.side == sidePanes:
				return []page.Effect{page.FocusNav{}}, true
			case p.side == sideContent && p.activeStageTab() != tabArtifacts && p.topic != "":
				out, _ := p.topicCommand(page.Command{Name: "topic"}, s)
				return out, true
			case p.side == sideTerminal || p.side == sideTabBar || p.side == sideContent:
				if page.UnifiedSideNav(s) {
					return []page.Effect{page.FocusNav{}}, true
				}
				p.side = sidePanes
				return nil, true
			}
		case "column":
			return p.nestedDo(page.Column{Step: in.N}, s)
		case "stage_tab":
			tab := p.shell.StepTab(in.N)
			if p.side == sideContent || p.side == sideTerminal {
				p.side = map[bool]string{true: sideTerminal, false: sideContent}[tab == tabLive]
			}
			if tab == tabLive && s != nil && s.Flag(domain.LivePaneAutoReadSetting, true) {
				return page.PaneReadEffects(s, p.paneID), true
			}
			return nil, true
		case "terminals":
			opened := false
			if p.shell.SetTab(tabLive) {
				p.side = sideTerminal
				opened = true
			} else if p.drawerAllowed && p.det.known() {
				p.drawerOpen, p.side = true, sideTerminal
				opened = true
			}
			if opened && s != nil && s.Flag(domain.LivePaneAutoReadSetting, true) {
				return page.PaneReadEffects(s, p.paneID), true
			}
			return nil, true
		case "tabbar_col":
			return p.nestedDo(page.Column{Step: in.N}, s)
		case "enter_stage", "inside":
			fromPanes := p.side == sidePanes
			if fromPanes {
				if it, ok := p.shell.SelectedItem(p.navList(s)); ok && it.IsPage() {
					return []page.Effect{page.GoTo{Page: it.PageID}}, true
				}
			}
			p.enterStage()
			if fromPanes && s != nil && s.Flag(domain.ViewAutoReadSetting, true) {
				return page.PaneReadEffects(s, p.paneID), true
			}
			return nil, true
		case "open":
			if p.side == sidePanes {
				if it, ok := p.shell.SelectedItem(p.navList(s)); ok {
					if it.IsPage() {
						return []page.Effect{page.GoTo{Page: it.PageID}}, true
					}
					if it.Section == panenav.SecNeedsYou {
						if effs := panenav.NeedJumpEffects(s, it); len(effs) > 0 {
							if it.Record.StringProp("runStatus") == "needs_input" {
								if p.shell.SetTab(tabLive) {
									p.side = sideTerminal
								} else if p.drawerAllowed && p.det.known() {
									p.drawerOpen, p.side = true, sideTerminal
								}
							}
							return effs, true
						}
					}
				}
			}
			if p.side == sidePanes || p.side == sideTabBar {
				fromPanes := p.side == sidePanes
				p.enterStage()
				if fromPanes && s != nil && s.Flag(domain.ViewAutoReadSetting, true) {
					return page.PaneReadEffects(s, p.paneID), true
				}
				return nil, true
			}
			if onArts {
				return p.openArtifact(s), true
			}
		case "move":
			if onArts {
				if in.N < 0 && p.shell.ArtIdx() <= 0 {
					p.side = sideTabBar
				} else {
					setArt(p.shell.ArtIdx() + in.N)
				}
				return nil, true
			}
		}
	}
	return nil, false
}

func (d detail) subtitle() string {
	return strings.Join(slices.DeleteFunc([]string{d.branch, d.note}, func(v string) bool { return v == "" }), " · ")
}

// SideNav exposes By pane's grouped live and closed panes to the shell's unified left rail.
func (p *Page) SideNav(s page.Snapshot) page.SideNav {
	if s == nil || !s.Flag(domain.NestedPaneNavSetting, true) {
		return page.SideNav{}
	}
	nav := p.navList(s)
	return nav.SideNav(s, "Panes", p.paneID, s.Flag(StablePanesSetting, true), p.pal)
}

func (p *Page) drawNested(c page.Canvas, s page.Snapshot) {
	if c.Area.W < 30 || c.Area.H < 10 {
		p.shell.DrawMessage(c, s, c.Area, "Panes needs more room")
		return
	}
	c.Screen.FillRect(c.Area, ' ', c.Palette.Text, c.Palette.Bg, 0)
	rail := panestage.FocusNav
	if page.UnifiedSideNav(s) {
		rail = panestage.FocusStage
	}
	p.shell.SetFocus(cmp.Or(map[string]string{sidePanes: rail, sideTabBar: panestage.FocusTabBar}[p.side], panestage.FocusStage))
	p.shell.SetPaneID(p.paneID)
	p.syncStageTabs(s)
	arts := p.artifacts(s)
	_, tabs := p.stageTabDefs(s, len(arts))
	rightHint := "tab · h rail"
	if len(tabs) <= 1 {
		rightHint = strings.TrimPrefix(rightHint, "tab · ")
	}
	hdr := panenav.StageHeader{
		State:     panenav.StateIdle,
		Tabs:      tabs,
		RightHint: rightHint,
	}
	if p.det.known() {
		pane := p.det.pane()
		hdr.PaneTitle, hdr.Project, hdr.ProjectColor, hdr.State, hdr.Subtitle = pane.title, pane.project, pane.color, panenav.State(pane.state), p.det.subtitle()
	}
	p.hideRail = panestage.HideRail(s)
	body, _ := p.shell.DrawChrome(c, s, p.navList(s), "Panes", p.data.stable(), hdr, p.hideRail)
	if body.H <= 0 {
		return
	}
	switch p.shell.Tab() {
	case tabLive:
		if !p.det.known() || !p.det.pane().open {
			p.shell.DrawMessage(c, s, body, map[bool]string{true: "This pane is closed — no live terminal running.", false: "No pane selected."}[p.det.known()])
		} else if c.Terminal != nil && body.W > 2 {
			if p.side == sideTerminal && c.Live {
				c.Screen.FillRect(render.Rect{X: body.X, Y: body.Y, W: 1, H: body.H}, '▌', c.Palette.Focus, c.Palette.Bg, 0)
			}
			c.Terminal(page.Terminal{Pane: p.paneID, Area: render.Rect{X: body.X + 1, Y: body.Y, W: body.W - 2, H: body.H}, Focused: p.side == sideTerminal && c.Live})
		}
	case tabArtifacts:
		p.shell.DrawArtifacts(c, s, arts, body, p.side == sideContent)
	default:
		p.drawOverview(c, s, c.Area.Y, body.X, max(1, body.W-1), body.Y)
	}
}
