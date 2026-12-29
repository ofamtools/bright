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

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/declarative"
	"bright/internal/page/talk"
	"bright/internal/render"
	"bright/internal/tui/presenter"
	"bright/internal/tui/value"
)

//go:embed view.json
var viewRaw []byte

const (
	sidePanes   = "panes"
	sideContent = "content"

	stopWork   = "work"
	stopBadges = "badges"
	stopTopics = "topics"
	stopTalk   = "talk"

	scrollStep = 3
	sortEvery  = 300 * time.Millisecond
)

// Page keeps the sorted records, and where the owner reads.
type Page struct {
	host, workHost, badgesHost, topicsHost, talkHost, drawerHost, artHost *declarative.Host
	data                                                                  records
	sorted                                                                shelf
	det                                                                   detail
	stamp                                                                 string
	builtAt                                                               time.Time
	wake                                                                  time.Time
	loaded                                                                bool
	reloadSeq                                                             int

	paneID, rowKey, navKey, navLive, stageTab string
	navScroll, artIdx                         int
	nestedOn                                  bool
	side                                      string
	stop                                      string
	badge                                     string
	message                                   string
	read                                      talk.Reader
	topic                                     string
	story                                     talk.Stack
	chip                                      string
	row                                       string
	more                                      string
	uses                                      []talk.Use
	loose                                     talk.Use
	counted                                   string
	fix                                       talk.Fix
	mine                                      bool

	drawerOpen    bool
	drawerZoom    bool
	drawerAllowed bool
	prevSide      string

	lastW, lastH int
	pal          render.Palette
	ruler        *render.Screen
	now          time.Time
	storyLines   []talk.Placed
	storyFrom    int // the row of the first of them
	talkLines    []talk.Line

	sight            sight
	sights           int
	placed           func() layout
	placedAt, listAt int // the sight that placed and list are of
	list             []talk.Exchange
	laid             talk.Laid
	dotRooms         map[dotPlace]int
	linked, dotsOf   string // what dots are made of: as it is now, and for dotRooms
}

// Spec registers the page. Its keys go first so that esc can leave the right side.
func Spec() page.Spec {
	key := func(name, when string, in page.Intent) page.Key {
		return page.Key{Name: name, Mode: "normal", When: when, EndsCount: true, Intent: in}
	}
	inside, inTerm, inTabBar := "side==content && !counting", "side==terminal && !counting", "side==tabbar && !counting"
	keys := []page.Key{
		key("enter", "", page.Command{Name: "open"}),
		key("esc", "side==terminal", page.Command{Name: "panes"}),
		key("esc", "side==tabbar", page.Command{Name: "panes"}),
		key("esc", "side==panes && nested==true", page.Command{Name: "focus_nav"}),
		key("esc", "side==content && stageTab!=artifacts && chosen==topic", page.Command{Name: "topic"}),
		key("esc", "side==content", page.Command{Name: "panes"}),
		key("tab", "nested==true && !counting", page.Command{Name: "stage_tab", N: 1}),
		key("backtab", "nested==true && !counting", page.Command{Name: "stage_tab", N: -1}),
		key("v", "!counting", page.Command{Name: "toggle_drawer"}),
		key("z", "drawer==open && !counting", page.Command{Name: "drawer_zoom"}),
		key("i", "side==terminal", page.Command{Name: "drawer_attach"}),
		key("[", "side==terminal", page.Command{Name: "drawer_copy"}),
		key("o", "", page.Command{Name: "topics"}),
		key("c", "", page.Command{Name: "fix"}),
		key("a", "", page.Command{Name: "pane"}),
		key("t k", "", page.Command{Name: "task"}),
		key("L", "", page.Command{Name: "lane"}),
		key("f", "", page.Command{Name: "mine"}),
		key(domain.RepliesKey, "side==content && stop==talk", page.Command{Name: "replies"}),
	}
	for _, n := range []string{"h", "left"} {
		keys = append(keys, key(n, "side==panes && nested==true && !counting", page.Command{Name: "focus_nav"}), key(n, inTerm, page.Command{Name: "panes"}))
	}
	for _, n := range []string{"l", "right"} {
		keys = append(keys, key(n, "side==panes", page.Command{Name: "inside"}))
	}
	for _, n := range []string{"j", "down"} {
		keys = append(keys, key(n, inTabBar, page.Command{Name: "enter_stage"}))
	}
	keys = append(keys, key("space", "side==content && opens==yes", page.Command{Name: "open"}))
	for name, step := range map[string]int{"j": 1, "down": 1, "k": -1, "up": -1} {
		keys = append(keys, page.Key{Name: name, Mode: "normal", When: inside, Intent: page.Command{Name: "move", N: step}})
		keys = append(keys, page.Key{Name: name, Mode: "normal", When: inTerm, Intent: page.Command{Name: "drawer_scroll", N: step}})
	}
	for name, step := range map[string]int{"l": 1, "right": 1, "h": -1, "left": -1} {
		keys = append(keys, page.Key{Name: name, Mode: "normal", When: inside, Intent: page.Column{Step: step}})
		keys = append(keys, page.Key{Name: name, Mode: "normal", When: inTabBar, Intent: page.Command{Name: "tabbar_col", N: step}})
	}
	for name, step := range map[string]int{"ctrl+d": 1, "pgdn": 1, "ctrl+u": -1, "pgup": -1} {
		keys = append(keys, page.Key{Name: name, Mode: "normal", When: "side==content && stop==talk", Intent: page.Command{Name: "scroll", N: step}})
		keys = append(keys, page.Key{Name: name, Mode: "normal", When: "side==terminal", Intent: page.Command{Name: "drawer_scroll", N: step}})
	}
	return page.Spec{New: func() page.Page { return newPage() }, Keys: keys, KeysFirst: true}
}

func newPage() *Page {
	var parts map[string]json.RawMessage
	if err := json.Unmarshal(viewRaw, &parts); err != nil {
		panic("bypane view.json: " + err.Error())
	}
	noop := func(page.Intent, page.Snapshot) ([]page.Effect, bool) { return nil, true }
	p := &Page{side: sidePanes, stop: stopTalk, stageTab: tabOverview, drawerAllowed: true, pal: render.DefaultPalette(), ruler: render.NewScreen(1, 1), sorted: shelf{}, dotRooms: map[dotPlace]int{}}
	p.host = declarative.New(declarative.Spec{
		View: parts["page"], Arrange: presenter.NewList, HeadingLines: 1, Gap: 1, Sticky: true,
		MinW: 30, MinH: 10, Chrome: 5, Margin: true,
		Stamp: func(s page.Snapshot) string { return strconv.Itoa(p.reloadSeq) },
		Read:  p.readPanes, Do: p.do,
		Painters: map[string]declarative.Painter{
			"paneDots": func(at declarative.Place) { p.drawDots(at, p.host.Record(at.Line)) },
			"projDots": func(at declarative.Place) { p.drawDots(at, p.det.pane().rec) },
			"right":    p.drawRight,
		},
	})
	part := func(name string, read func(page.Snapshot) declarative.Reading, painters map[string]declarative.Painter) *declarative.Host {
		return declarative.New(declarative.Spec{
			View: parts[name], Arrange: presenter.NewList, Read: read, Do: noop, Painters: painters,
			Stamp: func(page.Snapshot) string { return strconv.Itoa(p.seen()) },
		})
	}
	p.workHost = part("work", p.readWork, map[string]declarative.Painter{
		"workDots": func(at declarative.Place) { p.drawDots(at, p.workHost.Record(at.Line)) },
	})
	p.badgesHost = part("badges", p.readBadges, nil)
	p.topicsHost = part("topics", p.readTopics, map[string]declarative.Painter{"storyLine": p.drawStoryLine})
	p.talkHost = part("talk", p.readTalk, map[string]declarative.Painter{"talkScroll": p.drawTalkScroll, "talkBody": p.drawTalkBody})
	p.drawerHost = part("drawer", p.readDrawer, map[string]declarative.Painter{"term": p.drawTerm})
	p.artHost = part("artifacts", p.readArtifacts, nil)
	return p
}

func (p *Page) WakeAt() time.Time { return p.wake }

func (p *Page) mineOnly() []talk.Exchange {
	if p.mine {
		return talk.Mine(p.det.said())
	}
	return p.det.said()
}

func (p *Page) focusedBadge() (badge, int) {
	i := max(0, slices.IndexFunc(p.det.chips(), func(b badge) bool { return b.kind == p.badge }))
	if i >= len(p.det.chips()) {
		return badge{}, -1
	}
	return p.det.chips()[i], i
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	f := p.host.Facts(s)
	f.Badge = page.Badge{Text: "◫ By pane", Color: "cyan"}
	f.ModeFor = "*"
	f.Extra = map[string]string{"side": p.side, "stop": p.stop, "topic": p.topic, "stageTab": p.activeStageTab()}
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
	}
	if p.drawerZoom {
		f.Extra["drawerZoom"] = "true"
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
		return f
	}
	if p.side == sidePanes {
		return f
	}
	f.Cursor = page.Cursor{}
	if p.opens() {
		f.Extra["opens"] = "yes"
	}
	if item, ok := p.focusedWork(); ok {
		f.Focused = item.Record()
	}
	if ex, ok := p.reading(); ok && p.stop == stopTalk {
		f.Focused = ex.Turn()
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
	if !p.loaded && s != nil {
		p.refresh(s)
	}
	out := p.host.Do(in, s)
	p.settle()
	return out
}

func (p *Page) do(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	if out, done := p.nestedDo(in, s); done {
		return out, true
	}
	switch in := in.(type) {
	case page.Settle:
		p.lastW, p.lastH = in.W, in.H
		p.refresh(s)
		return nil, false
	case page.Reveal:
		p.reveal(in.Record, s)
		return nil, true
	case page.Select:
		p.message = ""
		if p.side == sidePanes {
			p.choose(in.Index, s)
		} else {
			p.toRow(in.Index)
		}
		return nil, true
	case page.Column:
		p.column(in.Step)
		return nil, true
	case page.Window:
		p.window(in)
		return nil, true
	case page.Show:
		if i := p.data.rowOf(in.Record.ID); i >= 0 {
			p.choose(i, s)
		}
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
			if p.drawerZoom {
				p.side = sidePanes
			} else {
				p.side = sideContent
			}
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
		declarative.Text("pane", p.paneID), declarative.Text("rowKey", p.rowKey),
		declarative.Text("navKey", p.navKey), declarative.Text("stageTab", p.activeStageTab()),
		declarative.Text("side", p.side),
		declarative.Text("badge", p.badge), declarative.Text("topic", p.topic),
		declarative.Text("chip", p.chip), declarative.Text("focus", p.row),
		declarative.Text("more", p.more), declarative.Flag("mine", p.mine),
		declarative.Flag("drawer", p.drawerOpen), declarative.Flag("drawerZoom", p.drawerZoom),
		declarative.Text("before", p.prevSide),
		keptField("read", p.read.Keep()), keptField("story", p.story.Keep()),
	}
	if p.side == sideContent {
		own = append(own, declarative.Text("stop", p.stop))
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
		Pane, RowKey, NavKey, StageTab, Side, Stop, Badge, Topic, Chip, Focus, More, Before string
		Read, Story                                                                         talk.Kept
		Mine, Drawer, DrawerZoom                                                            bool
	}
	if !page.ReadKept(raw, &k) {
		return
	}
	p.mine, p.paneID, p.rowKey, p.navKey = k.Mine, k.Pane, k.RowKey, k.NavKey
	if slices.Contains(stageTabOrder, k.StageTab) {
		p.stageTab = k.StageTab
	}
	p.refresh(s)
	p.host.Resume(raw, s)
	p.focusSaved(k.RowKey, k.Pane)
	if i, ok := p.host.Current(); ok {
		p.choose(i, s)
	}
	if p.nestedOn {
		nav := p.navList(s)
		if i := nav.RowOfKey(k.NavKey); i >= 0 {
			p.selectNavItem(nav.Items[i], s)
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
	p.badge, p.topic, p.chip, p.row, p.more = k.Badge, k.Topic, k.Chip, k.Focus, k.More
	p.read.Return(k.Read)
	p.story.Return(k.Story)
	p.settle()
}

func (p *Page) focusSaved(key, paneID string) {
	rows := p.data.panes()
	if key != "" && p.data.rowOfKey(key) >= 0 {
		p.host.Focus(key)
		return
	}
	if paneID == "" {
		return
	}
	if i := p.data.panesRowOf(paneID); i >= 0 {
		p.host.Focus(rowKey(rows[i]))
	} else if i := p.data.rowOf(paneID); i >= 0 {
		p.host.Focus(rowKey(rows[i]))
	}
}

func (p *Page) refresh(s page.Snapshot) {
	if s == nil {
		return
	}
	p.nestedOn = s.Flag(domain.NestedPaneNavSetting, true)
	p.drawerAllowed = s.Flag(domain.ByPaneTerminalDrawerSetting, true)
	if !p.drawerAllowed && p.drawerOpen {
		p.closeDrawer()
	}
	var live, names strings.Builder
	for rec := range s.LivePanes() {
		live.WriteString(rec.ID + rec.StringProp("runStatus") + " ")
		names.WriteString(rec.StringProp("taskId") + rec.StringProp("title") + " ")
	}
	p.navLive = live.String()
	stamp := fmt.Sprintf("%d %d %t %t %q %s %s", s.Epoch(), s.Version(), s.Flag(StablePanesSetting, true), p.nestedOn, s.Search(), s.FilterMode("*").ID, p.navLive)
	p.linked = stamp + names.String()
	now := s.Now()
	if page.NewActivePanes(s).Only() {
		stamp += now.Format(" 15:04")
	}
	switch {
	case stamp == p.stamp:
		p.wake = time.Time{}
		return
	case p.loaded && now.Sub(p.builtAt) < sortEvery:
		p.wake = p.builtAt.Add(sortEvery)
		return
	}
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
}

func (p *Page) choose(i int, s page.Snapshot) {
	rows := p.data.panes()
	if len(rows) == 0 {
		return
	}
	idx := max(0, min(i, len(rows)-1))
	row := rows[idx]
	p.rowKey = rowKey(row)
	p.navKey = p.rowKey
	p.host.Focus(p.rowKey)
	if row.rec.ID == p.paneID && p.det.known() {
		return
	}
	p.moveTo(row.rec.ID)
	p.det = p.data.detail(s, row)
}

func (p *Page) moveTo(paneID string) {
	p.paneID, p.badge, p.topic, p.chip, p.row, p.more, p.artIdx = paneID, "", "", "", "", "", 0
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
	case p.stop == stopTopics || p.stop == stopWork:
		p.fold(step)
	case p.stop == stopBadges:
		_, i := p.focusedBadge()
		if next := i + step; next >= 0 && next < len(p.det.chips()) {
			p.badge = p.det.chips()[next].kind
		} else if next < 0 {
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
	case "badge":
		p.side, p.stop, p.badge = sideContent, stopBadges, in.ID
		if in.Double {
			return p.open(s)
		}
	case "topic":
		p.side, p.stop, p.chip = sideContent, stopTopics, in.ID
		if in.Double && p.asRows() {
			return nil
		}
		return p.openTopic()
	case "work":
		p.side, p.stop, p.row = sideContent, stopWork, in.ID
		if in.Double != p.opens() {
			return p.open(s)
		}
	case "stop":
		p.side, p.stop = sideContent, in.ID
	case "term", "drawer":
		if p.drawerVisible() {
			p.side = sideTerminal
		}
	case "drawer_toggle":
		return p.toggleDrawer()
	case "drawer_zoom":
		return p.toggleDrawerZoom()
	case "drawer_close":
		p.closeDrawer()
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
			p.stageTab = tabOverview
		}
		return p.toggleDrawer()
	case "drawer_zoom":
		return p.toggleDrawerZoom()
	case "drawer_attach":
		return p.attachDrawer()
	case "drawer_copy":
		if p.det.known() && p.det.pane().open {
			return []page.Effect{page.CopyMode{Pane: p.paneID}}
		}
		return nil
	case "drawer_scroll":
		if p.det.known() && p.det.pane().open {
			return []page.Effect{page.ScrollPane{Pane: p.paneID, Delta: -in.N}}
		}
		return nil
	case "inside":
		if p.drawerVisible() && p.drawerZoom {
			p.side = sideTerminal
		} else {
			p.toSide(true)
		}
	case "panes":
		p.side = sidePanes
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
		return []page.Effect{page.Status{Text: fmt.Sprintf("Hid %s that you did not send · f shows them", plural(others, "text"))}}
	case "question":
		kind, id, _ := strings.Cut(in.Arg, ":")
		if rec, ok := s.Record(domain.Ref{Kind: kind, ID: id}); ok {
			return []page.Effect{page.Follow{Record: rec}}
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
	case "pane":
		if p.side == sideTerminal {
			return p.attachDrawer()
		}
		if !p.det.pane().open {
			return []page.Effect{page.Follow{Record: p.det.pane().rec}}
		}
		return []page.Effect{page.Attach{Pane: p.paneID, OnAgents: true}}
	case "task":
		if p.det.taskKey() == "" {
			return []page.Effect{page.Status{Text: "This pane has no task", IsErr: true}}
		}
		return []page.Effect{page.Follow{Record: domain.Record{Kind: "task", ID: p.det.taskKey()}}}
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
		if p.drawerVisible() && p.drawerZoom {
			p.side = sideTerminal
		} else {
			p.toSide(true)
		}
		return nil
	}
	switch p.stop {
	case stopWork:
		return p.openWork(s)
	case stopTalk:
		if ex, ok := p.reading(); ok {
			return []page.Effect{page.Follow{Record: ex.Turn()}}
		}
	case stopTopics:
		return p.openTopic()
	case stopBadges:
		b, i := p.focusedBadge()
		if i < 0 {
			return nil
		}
		switch {
		case b.kind == "questions":
			groups := questionGroups(b.recs)
			if len(groups) == 1 {
				return []page.Effect{page.Follow{Record: b.recs[0]}}
			}
			pick := page.Pick{Title: b.label + " of " + p.det.pane().title, Hint: "enter opens that group in Decisions", Arg: "question"}
			for _, g := range groups {
				pick.Choices = append(pick.Choices, page.Choice{
					ID: g[0].Ref().String(), Label: questionGroupTitle(g[0]), Detail: g[0].Title(), Badge: plural(len(g), "decision"),
				})
			}
			return []page.Effect{pick}
		case b.kind == "messages":
			return []page.Effect{page.Run{Action: "ui.message.review", Args: map[string]any{"paneId": p.paneID}}}
		case len(b.recs) == 1:
			return []page.Effect{page.Open{Ref: b.recs[0].Ref()}}
		}
		pick := page.Pick{Title: b.label + " of " + p.det.pane().title, Hint: "enter opens it", Arg: "record"}
		for _, rec := range b.recs {
			pick.Choices = append(pick.Choices, page.Choice{
				ID: rec.Kind + ":" + rec.ID, Label: rec.Title(), Detail: rec.StringProp("status"), Badge: domain.AgeSince(rec.UpdatedAt, s.Now()),
			})
		}
		return []page.Effect{pick}
	}
	return nil
}

func (p *Page) settle() {
	p.settleTopics()
	p.settleFocus()
	if _, i := p.focusedBadge(); i >= 0 {
		p.badge = p.det.chips()[i].kind
	}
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
