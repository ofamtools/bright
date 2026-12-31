package panenav

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewRaw []byte

var viewParts = func() map[string]json.RawMessage {
	var parts map[string]json.RawMessage
	if err := json.Unmarshal(viewRaw, &parts); err != nil {
		panic("panenav view.json: " + err.Error())
	}
	return parts
}()

// RailConfig controls how DrawRail renders the nested left pane navigation rail.
type RailConfig struct {
	Title, SelectedTitle, SelectedKey, ActivePaneID string
	StablePanes, Focused, Live                      bool
	Now                                             time.Time
}

// Tab describes one view tab in the Focus stage header.
type Tab struct {
	ID, Label string
	Dot       bool
	Count     int
}

// StageHeader configures the 3-row Focus header and tab strip drawn above the stage content.
type StageHeader struct {
	PaneTitle, Project, Subtitle, ActiveTab, RightHint string
	ProjectColor                                       vt.Color
	State                                              State
	Tabs                                               []Tab
	TabBarFocused, StageFocused, Live                  bool
	FocusedTabIdx                                      int
}

// Chrome holds declarative hosts for drawing the nested left rail and Focus stage header.
type Chrome struct {
	rail, stage *declarative.Host
	seq         int
	railRead    func() declarative.Reading
	stageRead   func() declarative.Reading
}

// NewChrome constructs a declarative renderer for the shared rail and Focus stage header.
func NewChrome() *Chrome {
	noop := func(page.Intent, page.Snapshot) ([]page.Effect, bool) { return nil, true }
	ch := &Chrome{}
	ch.rail = declarative.New(declarative.Spec{
		View: viewParts["rail"], Arrange: presenter.NewList, HeadingLines: 1, Gap: 1, Sticky: true,
		Stamp: func(page.Snapshot) string { return strconv.Itoa(ch.seq) },
		Read: func(page.Snapshot) declarative.Reading {
			if ch.railRead != nil {
				return ch.railRead()
			}
			return declarative.Reading{}
		},
		Do: noop,
	})
	ch.stage = declarative.New(declarative.Spec{
		View: viewParts["stage"], Arrange: presenter.NewList,
		Stamp: func(page.Snapshot) string { return strconv.Itoa(ch.seq) },
		Read: func(page.Snapshot) declarative.Reading {
			if ch.stageRead != nil {
				return ch.stageRead()
			}
			return declarative.Reading{}
		},
		Do: noop,
	})
	return ch
}

// DrawRail draws the declarative nested left rail inside c.Area.
func (ch *Chrome) DrawRail(c page.Canvas, s page.Snapshot, list List, cfg RailConfig) {
	if c.Area.W < 12 || c.Area.H < 5 {
		return
	}
	pal := c.Palette
	ch.railRead = func() declarative.Reading { return buildRailReading(list, cfg, pal) }
	ch.seq++
	ch.rail.Refresh(s)
	if cfg.SelectedKey != "" {
		ch.rail.Focus(cfg.SelectedKey)
	}
	ch.rail.Draw(c, s)
	ch.railRead = nil
}

// DrawStageHeader renders the 3-row Focus header and tab strip and returns the body rect.
func (ch *Chrome) DrawStageHeader(c page.Canvas, s page.Snapshot, hdr StageHeader) render.Rect {
	if c.Area.W < 10 || c.Area.H < 4 {
		return c.Area
	}
	pal := c.Palette
	ch.stageRead = func() declarative.Reading { return buildStageReading(hdr, pal) }
	ch.seq++
	ch.stage.Refresh(s)
	sub := c
	sub.Area = render.Rect{X: c.Area.X, Y: c.Area.Y, W: c.Area.W, H: 3}
	ch.stage.Draw(sub, s)
	ch.stageRead = nil
	return render.Rect{X: c.Area.X, Y: c.Area.Y + 3, W: c.Area.W, H: c.Area.H - 3}
}

func buildRailReading(list List, cfg RailConfig, pal render.Palette) declarative.Reading {
	crumb := cfg.Title
	if cfg.SelectedTitle != "" {
		crumb += " › " + cfg.SelectedTitle
	}
	out := declarative.Reading{Values: func() []value.Field {
		return []value.Field{
			declarative.Text("backID", "pages"),
			declarative.Text("title", cfg.Title),
			declarative.Text("openCount", fmt.Sprintf("%d open", list.OpenCount)),
			declarative.Text("crumb", crumb),
			declarative.Text("filters", cmp.Or(strings.Join(list.Filters, " "), "──────────────────────────────")),
			declarative.Flag("railLive", cfg.Focused && cfg.Live),
		}
	}}
	for _, it := range list.Items {
		secName := SectionName(it.Section, cfg.StablePanes)
		secTone := map[Section]string{SecUnread: "gold", SecNeedsYou: "orange", SecWorking: "emerald", SecPanes: "cyan"}[it.Section]
		if secTone == "" {
			secTone = "muted"
		}
		secLabel := fmt.Sprintf("%s (%d)", secName, list.SectionCounts[it.Section])
		sel := it.Key == cfg.SelectedKey
		activePane := !it.IsPage() && it.PaneID != "" && it.PaneID == cfg.ActivePaneID
		out.Lines = append(out.Lines, declarative.Line{
			Key: it.Key, Section: secName, Heading: true, Record: it.Record,
			Values: func() []value.Field {
				if it.IsPage() {
					return []value.Field{
						declarative.Toned("secLabel", secLabel, secTone),
						declarative.Flag("isPage", true), declarative.Flag("sel", sel),
						declarative.Text("pageID", it.PageID), declarative.Text("pageKey", it.PageKey),
						declarative.Text("title", it.Title),
					}
				}
				mark, markTone := StateTone(it.State)
				if it.Section == SecUnread {
					mark, markTone = "●", "gold"
				}
				titleTone := "text"
				if it.State == StateClosed {
					titleTone = "muted"
				} else if it.Assigned && !(sel && cfg.Focused && cfg.Live) && !(sel || activePane) {
					titleTone = ColorTone(it.Color, pal)
				}
				needText := ""
				if unread := it.unreadBadge(); it.Section != SecUnread && unread != "" {
					needText = " " + unread
				}
				if it.Need != "" {
					needText += " " + it.Need
				}
				return []value.Field{
					declarative.Toned("secLabel", secLabel, secTone),
					declarative.Flag("isPage", false), declarative.Flag("sel", sel), declarative.Flag("activePane", activePane),
					declarative.Toned("bar", "▎", ColorTone(it.Color, pal)),
					declarative.Toned("mark", mark, markTone),
					declarative.Toned("title", it.Title, titleTone),
					declarative.Flag("hasNeed", needText != ""), declarative.Text("need", needText),
					declarative.Text("age", " "+domain.AgeSince(it.At, cfg.Now)),
				}
			},
		})
	}
	return out
}

func buildStageReading(hdr StageHeader, pal render.Palette) declarative.Reading {
	mark, markTone := StateTone(hdr.State)
	head := []declarative.Word{{Text: cmp.Or(hdr.PaneTitle, "No pane selected"), Tone: "text", Bold: true}}
	if hdr.Project != "" {
		head = append(head, declarative.Word{Text: "  ◆ " + hdr.Project, Tone: ColorTone(hdr.ProjectColor, pal)})
	}
	out := declarative.Reading{Values: func() []value.Field {
		return []value.Field{
			declarative.Flag("stageLive", hdr.StageFocused && hdr.Live && !hdr.TabBarFocused),
			declarative.Flag("tabBarLive", hdr.TabBarFocused && hdr.Live),
			declarative.Words("head", head...),
			declarative.Toned("statusPill", " "+mark+" "+StateLabel(hdr.State)+" ", markTone),
			declarative.Text("rightHint", hdr.RightHint),
			declarative.Text("subtitle", cmp.Or(hdr.Subtitle, "────────────────────────────────────────────────────────────────────────────")),
		}
	}}
	for i, tab := range hdr.Tabs {
		label := tab.Label
		if tab.Dot {
			label = "● " + label
		}
		if tab.Count > 0 {
			label += fmt.Sprintf(" (%d)", tab.Count)
		}
		out.Lines = append(out.Lines, declarative.Line{
			Key: tab.ID,
			Values: func() []value.Field {
				return []value.Field{
					declarative.Text("label", " "+label+" "),
					declarative.Flag("tabActive", tab.ID == hdr.ActiveTab),
					declarative.Flag("tabFocused", hdr.TabBarFocused && hdr.Live && i == hdr.FocusedTabIdx),
				}
			},
		})
	}
	return out
}
