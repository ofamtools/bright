package dispatch

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// pageTabList is what page.tabs answers.
type pageTabList struct {
	Place  string           `json:"place"`
	Wide   string           `json:"wideWindow"`
	Middle string           `json:"middleWindow"`
	Small  string           `json:"smallWindow"`
	Tabs   []domain.PageRow `json:"tabs"`
	Groups []pageGroup      `json:"groups,omitempty"`
	Hidden []domain.PageRow `json:"hidden,omitempty"`
}

// pageGroup is a group of the list, with the key that its pages carry.
type pageGroup struct {
	Key    string `json:"key"`
	Title  string `json:"title"`
	Closed bool   `json:"closed,omitempty"`
	Hidden bool   `json:"hidden,omitempty"`
}

func (l pageTabList) summary() string {
	fresh, asks := 0, 0
	for _, row := range l.Tabs {
		if row.Sign != "" {
			fresh++
		}
		asks += row.New
	}
	text := fmt.Sprintf("%d tabs at the %s, %d not looked at", len(l.Tabs), l.Place, fresh)
	if asks > 0 {
		text += fmt.Sprintf(", new decisions: %d", asks)
	}
	return text
}

// pageRows are the pages of the list in Mabuchii's own order.
func (d *Dispatcher) pageRows(ctx context.Context) ([]domain.PageRow, error) {
	pages, err := d.store.List(ctx, domain.Query{Kind: "page"})
	if err != nil {
		return nil, err
	}
	on := func(id string) bool { return d.settingText(ctx, id) != "false" }
	keep := 60
	if n, err := strconv.Atoi(d.settingText(ctx, domain.PageTabsKeepSetting)); err == nil {
		keep = n
	}
	in := domain.PageListInput{
		Pages: pages, Now: time.Now(), Keep: time.Duration(keep) * time.Minute, NewTabs: on(domain.PageTabsSetting),
		TaskTitle: func(id string) string {
			task, _ := d.store.Get(ctx, domain.Ref{Kind: "task", ID: id})
			return task.Title()
		},
	}
	pins := domain.PinTokens(d.settingText(ctx, "ui.pinned_pages"))
	in.Main, in.Pinned = domain.ListedPages(pins, on)
	in.ConfigureNavigation(pins, func(id string) string { return d.settingText(ctx, id) })
	if d.settingText(ctx, domain.TabsPlaceSetting) == domain.TabsAtTop {
		domain.SortAsPinned(in.Pinned, pins)
	}
	for _, kind := range []string{"decision", "question"} {
		asks, err := d.store.List(ctx, domain.Query{Kind: kind})
		if err != nil {
			return nil, err
		}
		for _, ask := range asks {
			if domain.NeedsAnswer(ask) {
				in.Asks++
			}
			if domain.IsNewDecision(ask) {
				in.NewAsks++
			}
		}
	}
	if d.mux != nil {
		for _, pane := range d.mux.List() {
			if pane.Status == "exited" {
				continue
			}
			task := pane.TaskID
			if saved := d.paneRecord(ctx, pane.ID); strings.TrimSpace(saved.StringProp("taskId")) != "" {
				task = saved.StringProp("taskId")
			}
			in.Panes = append(in.Panes, domain.PaneWork{Task: task, Status: pane.Status})
		}
	}
	return in.OrderRows(), nil
}

func (d *Dispatcher) pageTabs(ctx context.Context) (pageTabList, error) {
	rows, err := d.pageRows(ctx)
	if err != nil {
		return pageTabList{}, err
	}
	view := d.pageOrderView(ctx)
	layout := view.Layout(rows)
	var groups []pageGroup
	for _, g := range layout.Groups {
		if g.Key != domain.PagesMain && (g.Shown() || g.Hidden) {
			groups = append(groups, pageGroup{Key: g.Key, Title: g.Title, Closed: !view.Open(g.Key), Hidden: g.Hidden})
		}
	}
	chosen := func(id string) string {
		rec, _ := d.store.Get(ctx, domain.Ref{Kind: "setting", ID: id})
		return domain.SettingChosen(rec)
	}
	return pageTabList{
		Place:  d.settingText(ctx, domain.TabsPlaceSetting),
		Wide:   chosen(domain.SideTabsWideSetting),
		Middle: chosen(domain.SideTabsMiddleSetting),
		Small:  chosen(domain.SideTabsSmallSetting),
		Tabs:   layout.Rows(),
		Groups: groups,
		Hidden: layout.Hidden,
	}, nil
}
