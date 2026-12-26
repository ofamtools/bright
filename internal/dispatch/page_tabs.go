package dispatch

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"bright/internal/domain"
)

// pageTabList is what page.tabs answers.
type pageTabList struct {
	Place  string           `json:"place"`
	Wide   string           `json:"wideWindow"`
	Middle string           `json:"middleWindow"`
	Small  string           `json:"smallWindow"`
	Tabs   []domain.PageRow `json:"tabs"`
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

func (d *Dispatcher) pageTabs(ctx context.Context) (pageTabList, error) {
	pages, err := d.store.List(ctx, domain.Query{Kind: "page", Limit: 500})
	if err != nil {
		return pageTabList{}, err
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
	in.Main, in.Pinned = domain.ListedPages(domain.PinTokens(d.settingText(ctx, "ui.pinned_pages")), on)
	for _, kind := range []string{"decision", "question"} {
		asks, err := d.store.List(ctx, domain.Query{Kind: kind})
		if err != nil {
			return pageTabList{}, err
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
	chosen := func(id string) string {
		rec, _ := d.store.Get(ctx, domain.Ref{Kind: "setting", ID: id})
		return domain.SettingChosen(rec)
	}
	return pageTabList{
		Place:  d.settingText(ctx, domain.TabsPlaceSetting),
		Wide:   chosen(domain.SideTabsWideSetting),
		Middle: chosen(domain.SideTabsMiddleSetting),
		Small:  chosen(domain.SideTabsSmallSetting),
		Tabs:   domain.PageList(in),
	}, nil
}
