package bypane

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/declarative"
	"bright/internal/page/panenav"
	"bright/internal/render"
	"bright/internal/tui/value"
	"bright/internal/vt"
)

const (
	sideTabBar   = "tabbar"
	tabOverview  = "overview"
	tabLive      = "live"
	tabArtifacts = "artifacts"
)

var stageTabOrder = []string{tabOverview, tabLive, tabArtifacts}

func nestedColumns(w int) layout {
	if railW := panenav.RailWidth(w); railW > 0 {
		return layout{listW: railW, x: railW + 2, w: max(1, w-railW-3)}
	}
	return layout{single: true, listW: w, x: 2, w: max(1, w-3)}
}

func (p *Page) contentW() int {
	if p.nestedOn {
		return nestedColumns(p.lastW).w
	}
	return columns(p.lastW).w
}

func (p *Page) activeStageTab() string {
	if slices.Contains(stageTabOrder, p.stageTab) {
		return p.stageTab
	}
	return tabOverview
}

func (p *Page) setStageTab(id string) {
	if !slices.Contains(stageTabOrder, id) {
		return
	}
	p.stageTab = id
	if p.side == sideContent || p.side == sideTerminal {
		p.side = map[bool]string{true: sideTerminal, false: sideContent}[id == tabLive]
	}
}

func (p *Page) enterStage() {
	if !p.det.known() {
		return
	}
	switch p.activeStageTab() {
	case tabLive:
		p.side = sideTerminal
	case tabArtifacts:
		p.side = sideContent
	default:
		if p.drawerVisible() && p.drawerZoom {
			p.side = sideTerminal
		} else {
			p.side, p.stop = sideContent, stopTalk
		}
	}
}

func (p *Page) navList(s page.Snapshot) panenav.List {
	if s == nil {
		return panenav.List{}
	}
	stable, key := p.data.stable(), p.stamp
	if v := versionOf(s, "pane", "decision", "question", "turn", "setting", "scope"); v != "" {
		key = fmt.Sprintf("%s|%t|%t|%q|%s|%s", v, stable, s.Flag("ui.scope_enabled", true), s.Search(), s.FilterMode("*").ID, p.navLive)
		if page.NewActivePanes(s).Only() {
			key += s.Now().Format(" 15:04")
		}
	}
	return kept(p.sorted, "panenav", fmt.Sprintf("%s|%v", key, p.pal), func() panenav.List {
		return panenav.Build(s, panenav.Options{IncludeClosed: true, IncludePages: true, StablePanes: stable, CurrentPageID: "bypane"}, p.pal)
	})
}

func (p *Page) syncNestedAfterRefresh(s page.Snapshot) {
	nav := p.navList(s)
	if len(nav.Items) == 0 {
		p.navKey = ""
		return
	}
	idx := nav.RowOfKey(p.navKey)
	if idx < 0 {
		idx = nav.RowOfKey(p.rowKey)
	}
	if idx < 0 {
		idx = nav.RowOfPane(p.paneID)
	}
	p.selectNavItem(nav.Items[max(0, idx)], s)
}

func (p *Page) selectNavItem(it panenav.Item, s page.Snapshot) {
	p.navKey = it.Key
	if it.IsPage() {
		return
	}
	p.rowKey = it.Key
	p.host.Focus(it.Key)
	if it.PaneID != p.paneID {
		p.moveTo(it.PaneID)
	}
	if i := p.data.rowOfKey(it.Key); i >= 0 {
		p.det = p.data.detail(s, p.data.panes()[i])
	} else if i := p.data.rowOf(it.PaneID); i >= 0 {
		p.det = p.data.detail(s, p.data.panes()[i])
	} else {
		row := p.data.row(s, it.Record, it.Record.StringProp("taskId"))
		row.open, row.state = it.Open, int(it.State)
		p.det = p.data.detail(s, row)
	}
}

func (p *Page) paneArtifacts(s page.Snapshot) []domain.Record {
	if !p.det.known() {
		return nil
	}
	seen, out := map[domain.Ref]bool{}, []domain.Record(nil)
	add := func(recs []domain.Record) {
		for _, rec := range recs {
			if rec.ID != "" && rec.Kind != "pane" && !rec.BoolProp("archived") && !seen[rec.Ref()] {
				seen[rec.Ref()] = true
				out = append(out, rec)
			}
		}
	}
	for _, b := range p.det.chips() {
		if b.kind != "messages" {
			add(b.recs)
		}
	}
	if s != nil {
		add(s.Artifacts(p.paneID, p.det.taskKey()))
	}
	return out
}

func (p *Page) readArtifacts(s page.Snapshot) declarative.Reading {
	arts, onArts := p.paneArtifacts(s), p.side == sideContent && p.activeStageTab() == tabArtifacts
	out := declarative.Reading{Values: func() []value.Field { return []value.Field{text("artCount", fmt.Sprint(len(arts)))} }}
	if len(arts) == 0 {
		out.Lines = []declarative.Line{{Key: "empty", Values: func() []value.Field { return []value.Field{flag("isEmpty", true)} }}}
		return out
	}
	selIdx := max(0, min(p.artIdx, len(arts)-1))
	for i, rec := range arts {
		i, rec := i, rec
		icon, tone := "·", "cyan"
		if s != nil {
			if ic, col := s.Style(rec.Kind); ic != "" {
				icon, tone = ic, cmp.Or(col, tone)
			}
		}
		st := strings.ReplaceAll(cmp.Or(rec.StringProp("status"), rec.StringProp("state"), rec.StringProp("laneStatus")), "_", " ")
		out.Lines = append(out.Lines, declarative.Line{
			Key: rec.Ref().String(), Record: rec,
			Values: func() []value.Field {
				return []value.Field{
					flag("isEmpty", false), flag("sel", onArts && i == selIdx), toned("icon", icon, tone),
					text("kindLabel", rec.Kind), text("title", cmp.Or(rec.Title(), rec.Kind)), text("status", st),
					text("age", fmt.Sprintf("%*s", ageW, domain.AgeSince(rec.UpdatedAt, p.now))),
				}
			},
		})
	}
	return out
}

func (p *Page) openArtifact(s page.Snapshot) []page.Effect {
	arts := p.paneArtifacts(s)
	if len(arts) == 0 {
		return nil
	}
	rec := arts[max(0, min(p.artIdx, len(arts)-1))]
	if rec.Kind == "question" || rec.Kind == "decision" {
		return []page.Effect{page.Follow{Record: rec}}
	}
	return []page.Effect{page.Open{Ref: rec.Ref()}}
}

func (p *Page) nestedFacts(s page.Snapshot, f page.Facts) page.Facts {
	f.Extra["nested"] = "true"
	switch {
	case p.side == sideTabBar, p.side == sideTerminal:
		f.Cursor = page.Cursor{}
	case p.side == sidePanes:
		nav := p.navList(s)
		f.Cursor = page.Cursor{At: max(0, nav.RowOfKey(p.navKey)), Size: len(nav.Items), Chrome: 4, RowHeight: 1}
	case p.side == sideContent && p.activeStageTab() == tabArtifacts:
		f.Cursor = page.Cursor{}
		if arts := p.paneArtifacts(s); len(arts) > 0 {
			idx := max(0, min(p.artIdx, len(arts)-1))
			f.Focused, f.HasFocused, f.Cursor = arts[idx], true, page.Cursor{At: idx, Size: len(arts), Chrome: 4, RowHeight: 1}
		}
	}
	return f
}

func (p *Page) nestedDo(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	if !p.nestedOn {
		return nil, false
	}
	onArts := p.side == sideContent && p.activeStageTab() == tabArtifacts
	setArt := func(idx int) {
		if arts := p.paneArtifacts(s); len(arts) > 0 {
			p.artIdx = max(0, min(idx, len(arts)-1))
		}
	}
	setNav := func(idx int) {
		if nav := p.navList(s); len(nav.Items) > 0 {
			p.selectNavItem(nav.Items[max(0, min(idx, len(nav.Items)-1))], s)
		}
	}
	switch in := in.(type) {
	case page.Select:
		p.message = ""
		if p.side == sidePanes {
			setNav(in.Index)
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
			p.enterStage()
			return nil, true
		case p.side == sideTabBar:
			if next := slices.Index(stageTabOrder, p.activeStageTab()) + in.Step; next < 0 {
				p.side = sidePanes
			} else if next < len(stageTabOrder) {
				p.stageTab = stageTabOrder[next]
			}
			return nil, true
		case p.side == sideTerminal && in.Step < 0, onArts:
			if in.Step < 0 {
				p.side = sidePanes
			}
			return nil, true
		}
	case page.Window:
		if !in.Vertical && (p.side == sidePanes || p.side == sideTabBar && in.Step < 0) {
			return p.nestedDo(page.Column{Step: in.Step}, s)
		}
	case page.Show:
		if nav := p.navList(s); len(nav.Items) > 0 {
			if i := nav.RowOfPane(in.Record.ID); i >= 0 {
				p.selectNavItem(nav.Items[i], s)
			}
		}
		return nil, true
	case page.Wheel:
		if in.Kind == "nav_pane" || in.Kind == "nav_page" {
			setNav(max(0, p.navList(s).RowOfKey(p.navKey)) + in.Delta)
			return nil, true
		}
		if in.Kind == "artifact" {
			setArt(p.artIdx + in.Delta)
			return nil, true
		}
	case page.Click:
		switch in.Kind {
		case "nav_back":
			return []page.Effect{page.FocusNav{}}, true
		case "nav_page":
			return []page.Effect{page.GoTo{Page: in.ID}}, true
		case "nav_pane":
			p.side = sidePanes
			if nav := p.navList(s); nav.RowOfKey(in.ID) >= 0 {
				p.selectNavItem(nav.Items[nav.RowOfKey(in.ID)], s)
			} else {
				setNav(in.Index)
			}
			if in.Double {
				p.enterStage()
			}
			return nil, true
		case "stage_tab":
			p.setStageTab(in.ID)
			p.enterStage()
			return nil, true
		case "artifact":
			p.side, p.stageTab = sideContent, tabArtifacts
			setArt(in.Index)
			if in.Double {
				return p.openArtifact(s), true
			}
			return nil, true
		}
	case page.Command:
		switch in.Name {
		case "focus_nav":
			return []page.Effect{page.FocusNav{}}, true
		case "stage_tab":
			p.setStageTab(stageTabOrder[(slices.Index(stageTabOrder, p.activeStageTab())+in.N+len(stageTabOrder))%len(stageTabOrder)])
			return nil, true
		case "tabbar_col":
			return p.nestedDo(page.Column{Step: in.N}, s)
		case "enter_stage", "inside":
			p.enterStage()
			return nil, true
		case "open":
			if p.side == sidePanes {
				if nav := p.navList(s); nav.RowOfKey(p.navKey) >= 0 && nav.Items[nav.RowOfKey(p.navKey)].IsPage() {
					return []page.Effect{page.GoTo{Page: nav.Items[nav.RowOfKey(p.navKey)].PageID}}, true
				}
				p.enterStage()
				return nil, true
			}
			if p.side == sideTabBar {
				p.enterStage()
				return nil, true
			}
			if onArts {
				return p.openArtifact(s), true
			}
		case "move":
			if onArts {
				if in.N < 0 && p.artIdx <= 0 {
					p.side = sideTabBar
				} else {
					setArt(p.artIdx + in.N)
				}
				return nil, true
			}
		}
	}
	return nil, false
}

func (p *Page) drawNested(c page.Canvas, s page.Snapshot) {
	area, pal := c.Area, c.Palette
	if area.W < 30 || area.H < 10 {
		c.Screen.DrawTruncated(area.X+1, area.Y+1, max(1, area.W-2), "By pane needs more room", pal.Muted, pal.Bg, 0)
		return
	}
	c.Screen.FillRect(area, ' ', pal.Text, pal.Bg, 0)
	nav, selTitle := p.navList(s), ""
	if i := nav.RowOfKey(p.navKey); i >= 0 {
		selTitle = nav.Items[i].Title
	} else if p.det.known() {
		selTitle = p.det.pane().title
	}
	railW := panenav.RailWidth(area.W)
	railCfg := panenav.RailConfig{
		Title: "By Pane", SelectedTitle: selTitle, SelectedKey: p.navKey, ActivePaneID: p.paneID,
		StablePanes: p.data.stable(), Focused: p.side == sidePanes, Live: c.Live, Scroll: p.navScroll, Now: p.now,
	}
	if railW == 0 {
		if p.side == sidePanes {
			p.navScroll = panenav.DrawRail(c.Screen, area, nav, railCfg, pal)
		} else {
			p.drawStage(c, s, area)
		}
		return
	}
	p.navScroll = panenav.DrawRail(c.Screen, render.Rect{X: area.X, Y: area.Y, W: railW, H: area.H}, nav, railCfg, pal)
	p.drawStage(c, s, render.Rect{X: area.X + railW, Y: area.Y, W: area.W - railW, H: area.H})
}

func (d detail) subtitle() string {
	return strings.Join(slices.DeleteFunc([]string{d.branch, d.note}, func(v string) bool { return v == "" }), " · ")
}

func (p *Page) drawStage(c page.Canvas, s page.Snapshot, stage render.Rect) {
	pal, arts, active := c.Palette, p.paneArtifacts(s), p.activeStageTab()
	hdr := panenav.StageHeader{
		Tabs:      []panenav.Tab{{ID: tabOverview, Label: "Overview"}, {ID: tabLive, Label: "Live", Dot: true}, {ID: tabArtifacts, Label: "Artifacts", Count: len(arts)}},
		ActiveTab: active, TabBarFocused: p.side == sideTabBar, FocusedTabIdx: slices.Index(stageTabOrder, active),
		StageFocused: p.side == sideContent || p.side == sideTerminal, Live: c.Live, RightHint: "tab switch · h rail",
	}
	if p.det.known() {
		pane := p.det.pane()
		hdr.PaneTitle, hdr.Project, hdr.ProjectColor, hdr.State = pane.title, pane.project, pane.color, panenav.State(pane.state)
		if pane.state == stateNeedsYou {
			hdr.Tabs[1].DotTone = "orange"
		}
		hdr.Subtitle = p.det.subtitle()
	}
	body := panenav.DrawStageHeader(c.Screen, stage, hdr, pal)
	if body.H <= 1 {
		return
	}
	content := render.Rect{X: body.X, Y: body.Y, W: body.W, H: body.H - 1}
	switch active {
	case tabLive:
		if !p.det.known() || !p.det.pane().open {
			msg := map[bool]string{true: "This pane is closed — no live terminal running.", false: "No pane selected."}[p.det.known()]
			c.Screen.DrawTruncated(content.X+2, content.Y+1, max(1, content.W-3), msg, pal.Muted, pal.Bg, vt.AttrItalic)
		} else {
			if p.side == sideTerminal && c.Live {
				c.Screen.FillRect(render.Rect{X: content.X, Y: content.Y, W: 1, H: content.H}, '▌', pal.Focus, pal.Bg, 0)
			}
			if c.Terminal != nil && content.W > 2 && content.H > 0 {
				c.Terminal(page.Terminal{Pane: p.paneID, Area: render.Rect{X: content.X + 1, Y: content.Y, W: content.W - 2, H: content.H}, Focused: p.side == sideTerminal && c.Live})
			}
		}
	case tabArtifacts:
		sub := c
		sub.Area = render.Rect{X: content.X, Y: content.Y, W: max(1, content.W-1), H: content.H}
		p.artHost.Refresh(s)
		if len(arts) > 0 {
			p.artHost.Focus(arts[max(0, min(p.artIdx, len(arts)-1))].Ref().String())
		}
		p.artHost.Draw(sub, s)
	default:
		p.drawOverview(c, s, c.Area.Y, content.X, max(1, content.W-1), content.Y)
	}
	c.Screen.DrawTruncated(stage.X+2, stage.Y+stage.H-1, max(1, stage.W-3), p.hint(), pal.Muted, pal.Bg, 0)
}
