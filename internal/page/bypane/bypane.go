// Package bypane is the By pane page: the panes on the left, and on the right what the chosen
// pane works on, the conversation with it one exchange at a time, and badges that open the
// page for what waits there. How it looks is in view.json.
package bypane

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/bypane/sections"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/page/panenav"
	"ofam.dev/mabuchii/internal/page/panestage"
	"ofam.dev/mabuchii/internal/page/talk"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewRaw []byte

const (
	sidePanes, sideContent                               = "panes", "content"
	stopWork, stopBadges, stopDocs, stopTopics, stopTalk = "work", "badges", "docs", "topics", "talk"
	scrollStep, sortEvery                                = 3, 300 * time.Millisecond
)

// Page keeps the sorted records, and where the owner reads.
type Page struct {
	host, workHost, badgesHost, docsHost, topicsHost, talkHost, drawerHost *declarative.Host
	shell                                                                  *panestage.Shell
	data                                                                   records
	sorted                                                                 shelf
	det                                                                    detail
	stamp                                                                  string
	reads                                                                  page.EveryNounBut
	settings                                                               page.SettingsRead
	builtAt, wake, now                                                     time.Time
	loaded, nestedOn, hideRail, mine                                       bool
	reloadSeq, lastW, lastH, storyFrom, headSub                            int

	paneID, rowKey, side, stop, badge, doc, message, topic, chip, row, more, counted, prevSide string
	read                                                                                       talk.Reader
	story                                                                                      talk.Stack
	uses                                                                                       []talk.Use
	loose                                                                                      talk.Use
	fix                                                                                        talk.Fix

	drawerOpen, drawerZoom, drawerAllowed bool
	talkZoom, convoZoomAllowed            bool
	accordionSetting                      bool
	accordionSet, accordionOn             bool
	accordionExpanded                     map[string]bool
	accordionRev                          int
	pal                                   render.Palette
	ruler                                 *render.Screen
	storyLines                            []talk.Placed
	storyAbove, storyBelow                bool
	talkLines                             []talk.Line

	sight                    sight
	sights, placedAt, listAt int
	scrolloff                int
	pastEnd                  bool
	placed                   func() layout
	list                     []talk.Exchange
	laid                     talk.Laid
	dotRooms                 map[dotPlace]int
	linked, dotsOf           string // what dots are made of: as it is now, and for dotRooms
	badgeRowsSeq             int
	badgeRowsPane            string
	badgeRowsKind            string
	badgeRowsLabel           string
	badgeRowsCount           int
	badgeRowsCache           []sections.DocRow
}

// keysPage names the page to the live keymap.
const keysPage = "by_pane"

// Spec registers the page. Keys claimed by minor.pane, minor.turn, or focused work/artifact nouns
// stay in Go; navigation, tab, drawer, and esc keys are in minor.page.by_pane and nestedNav.
func Spec() page.Spec {
	key := func(name, when string, in page.Intent) page.Key {
		return page.Key{Name: name, Mode: "normal", When: when, EndsCount: true, Intent: in}
	}
	return page.Spec{
		New:    func() page.Page { return newPage() },
		Cycles: cycles.All(cycles.SteppingWhen(cycles.Subtab, "nested==true", "stage_tab")),
		Keys: []page.Key{
			key("v", "!counting", page.Command{Name: "toggle_drawer"}),
			key("z", "drawer==open && !counting", page.Command{Name: "drawer_zoom"}),
			key("i", "side==terminal", page.Command{Name: "drawer_attach"}),
			key("o", "", page.Command{Name: "topics"}),
			key("c", "", page.Command{Name: "fix"}),
			key("a", "", page.Command{Name: "pane"}),
			key("f", "", page.Command{Name: "mine"}),
			key(domain.RepliesKey, "side==content && stop==talk", page.Command{Name: "replies"}),
			key("space", "side==content && opens==yes", page.Command{Name: "open"}),
		},
	}
}

func newPage() *Page {
	var parts map[string]json.RawMessage
	if err := json.Unmarshal(viewRaw, &parts); err != nil {
		panic("bypane view.json: " + err.Error())
	}
	noop := func(page.Intent, page.Snapshot) ([]page.Effect, bool) { return nil, true }
	p := &Page{shell: panestage.New(tabOverview, tabLive, tabArtifacts), side: sidePanes, stop: stopTalk, drawerAllowed: true, convoZoomAllowed: true, pal: render.DefaultPalette(), ruler: render.NewScreen(1, 1), sorted: shelf{}, dotRooms: map[dotPlace]int{}}
	p.host = declarative.New(declarative.Spec{
		View: parts["page"], Arrange: presenter.NewList, HeadingLines: 1, Gap: 1, Sticky: true,
		MinW: 30, MinH: 10, Chrome: 5, Margin: true,
		Stamp: func(s page.Snapshot) string { return strconv.Itoa(p.reloadSeq) },
		Read:  p.readPanes, Do: p.do,
		Painters: map[string]declarative.Painter{
			"paneDots": func(at declarative.Place) { p.drawDots(at, p.host.Record(at.Line)) },
			"projDots": func(at declarative.Place) { p.drawDots(at, p.det.pane().rec) },
			"subagents": func(at declarative.Place) {
				dotstrip.DrawSubagents(at.Canvas.Screen, at.Rect.X, at.Rect.Y, at.Rect.W, p.host.Record(at.Line), at.Back, at.Canvas.Palette, at.Snapshot)
			},
			"headSubagents": func(at declarative.Place) {
				dotstrip.DrawSubagents(at.Canvas.Screen, at.Rect.X, at.Rect.Y, at.Rect.W, p.det.pane().rec, at.Back, at.Canvas.Palette, at.Snapshot)
			},
			"right": p.drawRight,
		},
	})
	part := func(name string, read func(page.Snapshot) declarative.Reading, painters map[string]declarative.Painter) *declarative.Host {
		return declarative.New(declarative.Spec{
			View: parts[name], Arrange: presenter.NewList, Read: read, Do: noop, Painters: painters,
			Stamp: func(page.Snapshot) string { return strconv.Itoa(p.seen()) },
		})
	}
	p.workHost = part("work", p.readWork, map[string]declarative.Painter{"workDots": func(at declarative.Place) { p.drawDots(at, p.workHost.Record(at.Line)) }})
	p.badgesHost = part("badges", p.readBadges, nil)
	p.docsHost = part("docs", p.readDocs, nil)
	p.topicsHost = part("topics", p.readTopics, map[string]declarative.Painter{"storyLine": p.drawStoryLine})
	p.talkHost = part("talk", p.readTalk, map[string]declarative.Painter{"talkScroll": p.drawTalkScroll, "talkBody": p.drawTalkBody})
	p.drawerHost = part("drawer", p.readDrawer, map[string]declarative.Painter{"term": p.drawTerm})
	return p
}

func (p *Page) WakeAt() time.Time { return p.wake }

func (p *Page) mineOnly() []talk.Exchange {
	if p.mine {
		return talk.Mine(p.det.said())
	}
	return p.det.said()
}

func (p *Page) badges() []sections.Badge {
	all := p.det.chips()
	if !p.det.badgeSectionOn() || p.counted == "" {
		return all
	}
	idx := slices.IndexFunc(all, func(b sections.Badge) bool { return b.Kind() == sections.TopicsBadgeKind })
	if idx < 0 {
		return all
	}
	if len(p.uses) == 0 {
		return slices.Delete(slices.Clone(all), idx, idx+1)
	}
	want := sections.Plural(len(p.uses), "topic")
	if all[idx].Label() == want {
		return all
	}
	out := slices.Clone(all)
	out[idx] = out[idx].WithLabel(want)
	return out
}

func (p *Page) focusedBadge() (sections.Badge, int) {
	badges := p.badges()
	if len(badges) == 0 {
		return sections.Badge{}, -1
	}
	if p.badge != "" {
		if i := slices.IndexFunc(badges, func(b sections.Badge) bool { return b.Kind() == p.badge }); i >= 0 {
			return badges[i], i
		}
	}
	want := ""
	if p.det.badgeSectionOn() {
		want = p.det.defaultBadgeKind()
	}
	if i := sections.DefaultBadgeAt(badges, want); i >= 0 {
		return badges[i], i
	}
	return sections.Badge{}, -1
}

func (p *Page) selectBadge(kind string) {
	if p.badge == kind {
		return
	}
	p.badge = kind
	p.doc = ""
	if p.more == moreDocs || p.more == chipMore {
		p.more = ""
	}
	// Not stacked(): that asks for the selected badge, which is the new one by now.
	if p.det.badgeSectionOn() && kind != sections.TopicsBadgeKind && p.det.asRows() {
		p.topic = ""
	}
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	f := p.host.Facts(s)
	f.Badge = page.Badge{Text: "◫ Panes", Color: "cyan"}
	f.ModeFor, f.NewKind = "*", "pane"
	f.TerminalUnfocused = p.side != sideTerminal
	f.Extra = map[string]string{"side": p.side, "stop": p.stop, "topic": p.topic, "stageTab": p.activeStageTab(), "pane": p.paneID}
	f.Guards = map[string]string{"side": p.side, "stop": p.stop}
	if p.side != sidePanes || p.nestedOn {
		f.Extra["nestedNav"] = "true"
	}
	if page.NewActivePanes(s).Only() {
		f.Badge.Text += " · only active (F a)"
	}
	if p.topic != "" {
		f.Extra["chosen"] = "topic"
	}
	if p.message != "" {
		f.Extra["message"] = p.message
	}
	if p.drawerVisible() {
		f.Extra["drawer"] = "open"
		f.Guards["drawer"] = "open"
	}
	if p.drawerZoom {
		f.Extra["drawerZoom"] = "true"
	}
	if p.talkZoom {
		f.Extra["talkZoom"] = "true"
		f.Guards["talkZoom"] = "true"
	}
	if p.talkHidden(p.layout()) {
		f.Extra["talkHidden"] = "true"
		f.Guards["talkHidden"] = "true"
	}
	if p.det.known() {
		f.Focused, f.HasFocused = p.det.pane().rec, true
	}
	if p.nestedOn {
		f = p.nestedFacts(s, f)
		if p.side == sidePanes || p.side == sideTabBar || p.side == sideTerminal || p.activeStageTab() == tabArtifacts {
			return f
		}
	}
	if p.side == sideTerminal {
		f.Cursor = page.Cursor{}
	}
	if p.side == sideTerminal || p.side == sidePanes {
		return f
	}
	f.Cursor = page.Cursor{}
	if p.opens() {
		f.Extra["opens"] = "yes"
	}
	if item, ok := p.focusedWork(); ok && !item.Record().Ref().IsZero() {
		f.Focused, f.HasFocused = item.Record(), true
	}
	if rec, ok := p.focusedBadgeRecord(); ok {
		f.Focused, f.HasFocused = rec, true
	}
	if item, ok := p.focusedDoc(); ok && !item.Record().Ref().IsZero() {
		f.Focused, f.HasFocused = item.Record(), true
	}
	if rec, ok := p.focusedTopic(); ok {
		f.Focused, f.HasFocused = rec, true
	}
	if ex, ok := p.reading(); ok && p.stop == stopTalk {
		f.Focused, f.HasFocused, f.Extra["wheel"] = ex.Turn(), true, "text"
	}
	if at, n := p.cursor(); n > 0 {
		f.Cursor = page.Cursor{At: at, Size: n, Chrome: 1, RowHeight: 1}
	}
	return f
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	p.pal = c.Palette
	if s != nil {
		p.now = s.Now()
		if dot, _ := s.FocusedDot(); p.dotsOf != p.linked+dot.Ref.String() {
			p.dotsOf = p.linked + dot.Ref.String()
			clear(p.dotRooms)
		}
	}
	if p.nestedOn {
		p.drawNested(c, s)
		return
	}
	p.host.Draw(c, s)
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	if s != nil {
		p.now = s.Now()
	}
	if replied, ok := in.(page.PaneReplied); ok {
		if replied.PaneID != "" && p.paneID == replied.PaneID {
			p.read.Stay("")
			p.story = talk.NewStack()
			if s != nil {
				p.refresh(s, true)
			}
			p.settle()
		}
		return nil
	}
	if !p.loaded && s != nil {
		p.refresh(s, false)
	}
	before := p.side
	var out []page.Effect
	for _, effect := range p.host.Do(in, s) {
		if effs, handled := p.revealHere(effect, s); handled {
			out = append(out, effs...)
		} else {
			out = append(out, effect)
		}
	}
	p.settle()
	if p.nestedOn && page.UnifiedSideNav(s) {
		out = append(out, p.leaveHiddenRail(before, in)...)
	}
	return out
}

func (p *Page) do(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	if out, done := p.nestedDo(in, s); done {
		return out, true
	}
	switch in := in.(type) {
	case page.Settle:
		p.lastW, p.lastH = in.W, in.H
		p.scrolloff, p.pastEnd = in.Scrolloff, page.ScrollsPastEnd(s)
		p.refresh(s, false)
		p.headSub = 0
		if p.det.known() {
			p.headSub = dotstrip.SubagentRows(p.det.pane().rec, s)
		}
		return nil, false
	case page.Reveal:
		p.reveal(in.Record, s)
		return nil, true
	case page.Select:
		p.message = ""
		if p.side == sidePanes {
			p.choose(in.Index, s)
			if s != nil && s.Flag(domain.ViewAutoReadSetting, true) {
				return page.PaneReadEffects(s, p.paneID), true
			}
		} else {
			p.toRow(in.Index)
		}
		return nil, true
	case page.Column:
		fromPanes := p.side == sidePanes
		p.column(in.Step)
		if fromPanes && in.Step > 0 && s != nil && s.Flag(domain.ViewAutoReadSetting, true) {
			return page.PaneReadEffects(s, p.paneID), true
		}
		return nil, true
	case page.Window:
		p.window(in)
		return nil, true
	case page.Show:
		p.reveal(in.Record, s)
		return nil, true
	case page.Click:
		return p.click(in, s), true
	case page.Wheel:
		if in.Kind == "pane" {
			cur, _ := p.host.Current()
			p.choose(cur+in.Delta, s)
		} else {
			p.scroll(in.Delta * scrollStep)
		}
		return nil, true
	case page.Command:
		return p.command(in, s), true
	}
	return nil, false
}

func (p *Page) window(in page.Window) {
	if in.Vertical {
		if in.Step > 0 && p.drawerVisible() && p.side != sideTerminal {
			p.prevSide, p.side = p.side, sideTerminal
		} else if in.Step < 0 && p.side == sideTerminal {
			p.side = map[bool]string{true: sidePanes, false: sideContent}[p.drawerZoom]
		}
		return
	}
	if in.Step < 0 && p.side == sideTerminal {
		p.side = sidePanes
	} else if in.Step > 0 && p.side == sidePanes && p.drawerVisible() && p.drawerZoom {
		p.side = sideTerminal
	} else {
		p.toSide(in.Step > 0)
	}
}

func (p *Page) Keep(s page.Snapshot) any {
	own := []value.Field{
		text("pane", p.paneID), text("rowKey", p.rowKey), text("navKey", p.shell.NavKey()), text("stageTab", p.activeStageTab()),
		text("side", p.side), text("badge", p.badge), text("doc", p.doc), text("topic", p.topic), text("chip", p.chip), text("focus", p.row),
		text("more", p.more), flag("mine", p.mine), flag("drawer", p.drawerOpen), flag("drawerZoom", p.drawerZoom), flag("talkZoom", p.talkZoom),
		text("before", p.prevSide), keptField("read", p.read.Keep()), keptField("story", p.story.Keep()),
	}
	if p.side == sideContent {
		own = append(own, text("stop", p.stop))
	}
	return p.host.Keep(s, own...)
}

func keptField(name string, v any) value.Field {
	var fv value.FieldValue
	if raw, err := json.Marshal(v); err == nil {
		_ = fv.UnmarshalJSON(raw)
	}
	return value.Field{Name: name, Value: fv}
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k struct {
		Pane, RowKey, NavKey, StageTab, Side, Stop, Badge, Doc, Topic, Chip, Focus, More, Before string
		Read, Story                                                                              talk.Kept
		Mine, Drawer, DrawerZoom, TalkZoom                                                       bool
	}
	if !page.ReadKept(raw, &k) {
		return
	}
	p.mine, p.paneID, p.rowKey = k.Mine, k.Pane, k.RowKey
	p.shell.SetNavKey(k.NavKey)
	p.shell.SetPaneID(k.Pane)
	p.shell.SetTab(k.StageTab)
	p.refresh(s, false)
	p.host.Resume(raw, s)
	p.focusSaved(k.RowKey, k.Pane)
	if i, ok := p.host.Current(); ok {
		p.choose(i, s)
	}
	if p.nestedOn {
		if nav := p.navList(s); nav.RowOfKey(k.NavKey) >= 0 {
			p.selectNavIndex(nav.RowOfKey(k.NavKey), nav, s)
		}
	}
	if p.paneID != k.Pane || !p.det.known() {
		return // the pane is gone: its neighbour is chosen
	}
	if k.Side == sideContent || k.Side == sideTabBar && p.nestedOn {
		p.side, p.stop = k.Side, k.Stop
	}
	if k.Drawer && p.drawerAllowed {
		p.drawerOpen, p.drawerZoom, p.prevSide = true, k.DrawerZoom, k.Before
		if k.Side == sideTerminal {
			p.side = sideTerminal
		}
	} else if p.nestedOn && p.activeStageTab() == tabLive && k.Side == sideTerminal {
		p.side = sideTerminal
	}
	p.badge, p.doc, p.topic, p.chip, p.row, p.more = k.Badge, k.Doc, k.Topic, k.Chip, k.Focus, k.More
	if k.TalkZoom && p.convoZoomAllowed && p.hasTurns() {
		p.talkZoom = true
	}
	p.read.Return(k.Read)
	p.story.Return(k.Story)
	p.settle()
}

func (p *Page) focusSaved(key, paneID string) {
	rows := p.data.panes()
	if key != "" && p.data.rowOfKey(key) >= 0 {
		p.host.Focus(key)
	} else if paneID != "" {
		if i := p.data.panesRowOf(paneID); i >= 0 {
			p.host.Focus(rowKey(rows[i]))
		} else if i := p.data.rowOf(paneID); i >= 0 {
			p.host.Focus(rowKey(rows[i]))
		}
	}
}

func (p *Page) refresh(s page.Snapshot, immediate bool) {
	if s == nil {
		return
	}
	p.nestedOn = s.Flag(domain.NestedPaneNavSetting, true)
	p.hideRail = panestage.HideRail(s)
	p.drawerAllowed = s.Flag(domain.ByPaneTerminalDrawerSetting, true)
	if !p.drawerAllowed && p.drawerOpen {
		p.closeDrawer()
	}
	p.convoZoomAllowed = s.Flag(domain.ByPaneConvoZoomSetting, true)
	if !p.convoZoomAllowed && p.talkZoom {
		p.talkZoom = false
	}
	p.accordionSetting = s.Flag(domain.TurnThreadAccordionSetting, false)
	var live, names strings.Builder
	for rec := range s.LivePanes() {
		live.WriteString(rec.ID + rec.StringProp("runStatus") + rec.StringProp("harness") + " ")
		names.WriteString(rec.StringProp("taskId") + rec.StringProp("title") + " ")
	}
	stamp := fmt.Sprintf("%d %q %t %t %t %t %t %t %t %t %t %q %t %q %s|%s",
		p.reads.Version(s, "setting", "step", "step_signal"), p.settings.Stamp(s, "ui.*", "bypane.*", "scope.active"), s.Flag(StablePanesSetting, true), s.Flag(panenav.StableSortSetting, true),
		s.Flag(FullPaneInfoSetting, true), s.Flag(sections.AllDotBadgesSetting, true),
		s.Flag(sections.BadgeSectionSetting, true), s.Flag(sections.DocRowsSetting, true),
		s.Flag(sections.UnreadBadgeSetting, true), s.Flag(domain.ByPaneSimplifyTabsSetting, true), p.accordionSetting, defaultBadgeSetting(s), p.nestedOn,
		s.Search(), s.FilterMode("*").ID, live.String())
	p.linked = stamp + names.String()
	now := s.Now()
	if page.NewActivePanes(s).Only() {
		stamp += now.Format(" 15:04")
	}
	switch {
	case stamp == p.stamp:
		p.wake = time.Time{}
		return
	case !immediate && p.loaded && now.Sub(p.builtAt) < sortEvery:
		p.wake = p.builtAt.Add(sortEvery)
		return
	}
	restoreRow := p.keepRow()
	p.data, p.stamp, p.builtAt, p.loaded, p.wake = load(s, p.sorted).onlyActive(s, p.paneID), stamp, now, true, time.Time{}
	p.reloadSeq++
	p.host.Refresh(s)
	rows := p.data.panes()
	p.focusSaved(p.rowKey, p.paneID)
	p.det = detail{}
	if i, ok := p.host.Current(); ok && i < len(rows) {
		row := rows[i]
		p.rowKey = rowKey(row)
		if row.rec.ID != p.paneID {
			p.moveTo(row.rec.ID)
		}
		p.det = p.data.detail(s, row)
	}
	if p.nestedOn {
		p.syncNestedAfterRefresh(s)
	}
	if restoreRow != nil {
		restoreRow()
	}
}

func (p *Page) choose(i int, s page.Snapshot) {
	rows := p.data.panes()
	if len(rows) == 0 {
		return
	}
	idx := max(0, min(i, len(rows)-1))
	row := rows[idx]
	p.rowKey = rowKey(row)
	p.shell.SetNavKey(p.rowKey)
	p.host.Focus(p.rowKey)
	if row.rec.ID == p.paneID && p.det.known() {
		return
	}
	p.moveTo(row.rec.ID)
	p.det = p.data.detail(s, row)
}

func (p *Page) moveTo(paneID string) {
	p.paneID, p.badge, p.doc, p.topic, p.chip, p.row, p.more = paneID, "", "", "", "", "", ""
	p.shell.SetPaneID(paneID)
	p.shell.SetArtIdx(0)
	p.accordionExpanded = nil
	p.read.Stay("")
}

func (p *Page) toSide(content bool) {
	if content && p.det.known() && p.side == sidePanes {
		p.side, p.stop = sideContent, stopTalk
	} else if !content {
		p.side = sidePanes
	}
}

func (p *Page) column(step int) {
	switch {
	case p.side == sidePanes:
		p.toSide(step > 0)
	case p.stop == stopTalk:
		p.turn(step)
	case p.stop == stopTopics && !p.asRows():
		p.stepTopic(step)
	case p.stop == stopTopics || p.stop == stopWork || p.stop == stopDocs:
		p.fold(step)
	case p.stop == stopBadges:
		badges := p.badges()
		_, i := p.focusedBadge()
		if i < 0 && len(badges) > 0 && step > 0 {
			p.selectBadge(badges[0].Kind())
		} else if next := i + step; i >= 0 && next >= 0 && next < len(badges) {
			p.selectBadge(badges[next].Kind())
		} else if step < 0 && i <= 0 {
			p.side = sidePanes
		}
	}
}

func (p *Page) click(in page.Click, s page.Snapshot) []page.Effect {
	switch in.Kind {
	case "pane":
		p.side = sidePanes
		if i := p.data.rowOfKey(in.ID); i >= 0 {
			in.Index = i
		} else if i := p.data.rowOf(in.ID); i >= 0 {
			in.Index = i
		}
		p.choose(in.Index, s)
		if in.Double {
			p.toSide(true)
		}
		if s != nil && s.Flag(domain.ViewAutoReadSetting, true) {
			return page.PaneReadEffects(s, p.paneID)
		}
	case "badge":
		p.side, p.stop = sideContent, stopBadges
		p.selectBadge(in.ID)
		if in.Double {
			return p.open(s)
		}
	case "topic":
		p.side, p.stop, p.chip = sideContent, stopTopics, in.ID
		if in.Double && p.asRows() {
			return nil
		}
		return p.openTopic()
	case "doc":
		p.side, p.stop, p.doc = sideContent, stopDocs, in.ID
		if in.Double != p.opens() {
			return p.open(s)
		}
		if item, ok := p.focusedDoc(); ok && item.Action() == "" {
			if effs, handled := p.activateHere(item.Record(), s); handled {
				return effs
			}
		}
	case "work":
		p.side, p.stop, p.row = sideContent, stopWork, in.ID
		if in.Double != p.opens() {
			return p.open(s)
		}
		if item, ok := p.focusedWork(); ok {
			if effs, handled := p.activateHere(item.Record(), s); handled {
				return effs
			}
		}
	case "turn":
		return p.activateTurn(domain.Record{Kind: "turn", ID: in.ID}, s)
	case "stop":
		p.side, p.stop = sideContent, in.ID
	case "term", "drawer":
		if p.drawerVisible() {
			p.side = sideTerminal
		}
	case "drawer_toggle":
		return p.toggleDrawer(s)
	case "drawer_zoom":
		return p.toggleDrawerZoom(s)
	case "drawer_close":
		p.closeDrawer()
	case "talk_zoom":
		return p.toggleTalkZoom()
	case "accordion_toggle":
		p.toggleAccordion()
	case "accordion":
		p.toggleAccordionTurn(in.ID)
	}
	return nil
}

func (p *Page) command(in page.Command, s page.Snapshot) []page.Effect {
	if out, ok := p.topicCommand(in, s); ok {
		return out
	}
	switch in.Name {
	case "open":
		return p.open(s)
	case "toggle_drawer":
		if p.nestedOn && p.activeStageTab() != tabOverview {
			p.shell.SetTab(tabOverview)
		}
		return p.toggleDrawer(s)
	case "drawer_zoom":
		return p.toggleDrawerZoom(s)
	case "talk_zoom":
		return p.toggleTalkZoom()
	case "drawer_attach":
		return p.attachDrawer()
	case "terminals":
		if p.drawerAllowed && p.det.known() {
			p.drawerOpen, p.side = true, sideTerminal
			if s != nil && s.Flag(domain.LivePaneAutoReadSetting, true) {
				return page.PaneReadEffects(s, p.paneID)
			}
		}
	case "inside":
		fromPanes := p.side == sidePanes
		if p.drawerVisible() && p.drawerZoom {
			p.side = sideTerminal
		} else {
			p.toSide(true)
		}
		if fromPanes && s != nil && s.Flag(domain.ViewAutoReadSetting, true) {
			return page.PaneReadEffects(s, p.paneID)
		}
	case "panes":
		p.side = sidePanes
	case "esc":
		switch {
		case p.talkZoom:
			p.talkZoom = false
			p.side = sideContent
		case p.side == sideTerminal || p.side == sideTabBar:
			p.side = sidePanes
		case p.side == sideContent && p.activeStageTab() != tabArtifacts && p.topic != "":
			out, _ := p.topicCommand(page.Command{Name: "topic"}, s)
			return out
		case p.side == sideContent:
			p.side = sidePanes
		}
	case "column":
		p.column(in.N)
	case "move":
		p.move(in.N)
	case "scroll":
		p.scroll(in.N * max(scrollStep, p.layout().talkRows/2))
	case "replies":
		if ex, ok := p.reading(); ok {
			return []page.Effect{page.Run{Action: "turn.toggle_replies", Args: map[string]any{"id": ex.Turn().ID}}}
		}
	case "mine":
		p.mine = !p.mine
		p.read.ScrollBy(-p.read.Scroll())
		others := len(p.det.said()) - len(p.mineOnly())
		if !p.mine {
			return []page.Effect{page.Status{Text: "Showing every text again"}}
		}
		return []page.Effect{page.Status{Text: page.JoinHints(
			fmt.Sprintf("Hid %s that you did not send", sections.Plural(others, "text")),
			page.Hint("shows them", page.CommandKey(s, "by_pane", "mine", 0, "f")),
		)}}
	case "question":
		kind, id, _ := strings.Cut(in.Arg, ":")
		if rec, ok := s.Record(domain.Ref{Kind: kind, ID: id}); ok {
			return []page.Effect{page.Open{Ref: rec.Ref()}}
		}
		return nil
	case "record":
		kind, id, _ := strings.Cut(in.Arg, ":")
		return []page.Effect{page.Open{Ref: domain.Ref{Kind: kind, ID: id}}}
	}
	if !p.det.known() {
		return nil
	}
	switch in.Name {
	case "drawer_copy":
		if p.det.pane().open {
			return []page.Effect{page.CopyMode{Pane: p.paneID}}
		}
	case "drawer_scroll":
		if p.det.pane().open {
			return []page.Effect{page.ScrollPane{Pane: p.paneID, Delta: -in.N}}
		}
	case "pane":
		if p.side == sideTerminal {
			return p.attachDrawer()
		}
		if !p.det.pane().open {
			return []page.Effect{page.Open{Ref: p.det.pane().rec.Ref()}}
		}
		return []page.Effect{page.Attach{Pane: p.paneID, OnAgents: true}}
	case "task":
		if p.det.taskKey() == "" {
			return []page.Effect{page.Status{Text: "This pane has no task", IsErr: true}}
		}
		return []page.Effect{page.Open{Ref: domain.Ref{Kind: "task", ID: p.det.taskKey()}}}
	case "lane":
		if p.det.laneKey() == "" {
			return []page.Effect{page.Status{Text: "This pane has no lane", IsErr: true}}
		}
		return []page.Effect{page.Open{Ref: domain.Ref{Kind: "lane", ID: p.det.laneKey()}}}
	}
	return nil
}

func (p *Page) open(s page.Snapshot) []page.Effect {
	if !p.det.known() {
		return nil
	}
	if p.side == sideTerminal {
		return p.attachDrawer()
	}
	if p.side == sidePanes {
		return p.command(page.Command{Name: "inside"}, s)
	}
	switch p.stop {
	case stopWork:
		return p.openWork(s)
	case stopDocs:
		return p.openDoc()
	case stopTalk:
		return nil // Already reading this exchange. Keep its topic and scroll position.
	case stopTopics:
		return p.openTopic()
	case stopBadges:
		b, i := p.focusedBadge()
		if i < 0 {
			if badges := p.badges(); len(badges) > 0 {
				b, i = badges[0], 0
				p.selectBadge(b.Kind())
			}
		}
		if i >= 0 {
			if p.det.badgeSectionOn() {
				most := p.layout().most
				if b.Kind() == sections.TopicsBadgeKind && p.showTopicsSection() {
					p.stop = stopTopics
					if p.asRows() {
						if rows := p.topicSteps(most); len(rows) > 0 {
							p.chip = rows[0]
						}
					}
					return nil
				}
				if rows := p.docSteps(most); len(rows) > 0 {
					p.stop, p.doc = stopDocs, rows[0]
					return nil
				}
				return nil
			}
			return sections.OpenBadge(b, p.det.pane().title, p.paneID, s.Now())
		}
	}
	return nil
}

func (p *Page) settle() {
	p.read.SetScroll(p.scrolloff, p.pastEnd)
	p.story.SetScroll(p.scrolloff, p.pastEnd)
	p.settleTopics()
	if b, i := p.focusedBadge(); i >= 0 {
		p.badge = b.Kind()
	}
	if p.talkZoom && (!p.convoZoomAllowed || !p.hasTurns() || (p.nestedOn && p.activeStageTab() != tabOverview)) {
		p.talkZoom = false
	}
	p.settleFocus()
	if !p.det.known() {
		p.side = sidePanes
	}
	lay := p.layout()
	if !lay.ok {
		return
	}
	if p.stacked() {
		p.story.Settle(p.shown(), max(1, lay.talkRows-1), p.bodyIn(lay.w-storyIn))
		return
	}
	var lines []talk.Line
	if ex, ok := p.read.Current(p.shown()); ok {
		lines = p.bodyIn(lay.w)(ex)
	}
	p.read.Settle(lines, lay.talkRows)
}
