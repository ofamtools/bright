package panenav

import (
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

// SideNav projects cached pane timestamps against the current snapshot clock.
func (list List) SideNav(s page.Snapshot, title string, activePaneID string, stable bool, pal render.Palette) page.SideNav {
	now := s.Now()
	times := s.Flag("ui.pane_list_times", true)
	order := []Section{SecNeedsYou, SecWorking, SecPanes, SecClosed}
	tones := map[Section]string{
		SecNeedsYou: "orange",
		SecWorking:  "emerald",
		SecPanes:    "cyan",
		SecClosed:   "muted",
	}
	bySec := map[Section][]page.SideNavItem{}
	for _, it := range list.Items {
		if it.IsPage() || it.Section == SecUnread {
			continue
		}
		mark, markTone := StateTone(it.State)
		badge := it.Need
		if times && badge == "" {
			badge = domain.AgeSince(it.StateSince, now)
			if it.Section == SecPanes && badge != "" && !it.Record.CreatedAt.IsZero() {
				badge += "/" + domain.AgeSince(it.Record.CreatedAt, now)
			}
		}
		if unread := it.unreadBadge(); unread != "" {
			badge = strings.TrimSpace(unread + " " + badge)
		}
		bySec[it.Section] = append(bySec[it.Section], page.SideNavItem{
			ID:        it.Key,
			Label:     it.Title,
			Icon:      mark,
			Tone:      markTone,
			BarTone:   ColorTone(it.Color, pal),
			Badge:     badge,
			BadgeTone: markTone,
			Active:    it.PaneID != "" && it.PaneID == activePaneID,
			Record:    it.Record,
		})
	}
	out := page.SideNav{Title: title}
	if sec, ok := UnreadSection(list, activePaneID, pal); ok {
		out.Sections = append(out.Sections, sec)
	}
	for _, sec := range order {
		items := bySec[sec]
		if len(items) == 0 {
			continue
		}
		name := SectionName(sec, stable)
		out.Sections = append(out.Sections, page.SideNavSection{
			ID:    strings.ToLower(strings.ReplaceAll(name, " ", "_")),
			Title: name,
			Tone:  tones[sec],
			Count: len(items),
			Items: items,
		})
	}
	return out
}
