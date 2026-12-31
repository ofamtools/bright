package system

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

func sourceRecord(row domain.SystemRow, s page.Snapshot) (domain.Record, bool) {
	if s == nil {
		return domain.Record{}, false
	}
	if id, ok := strings.CutPrefix(row.ID, domain.SystemToolRow); ok && id != "" {
		if rec, found := s.Record(domain.Ref{Kind: domain.SystemSourceKind, ID: id}); found {
			return rec, true
		}
	}
	if row.Source != "" && row.Source != domain.SystemMabuchii {
		if rec, found := s.Record(domain.Ref{Kind: domain.SystemSourceKind, ID: row.Source}); found {
			return rec, true
		}
	}
	return domain.Record{}, false
}

func partName(part string) string {
	switch part {
	case domain.PartCPU:
		return "CPU"
	case domain.PartMemory:
		return "Memory"
	case domain.PartDisk:
		return "Disk"
	default:
		return part
	}
}

func safetyColor(safety string) string {
	switch safety {
	case domain.SystemSafe:
		return "emerald"
	case domain.SystemCareful:
		return "amber"
	default:
		return "muted"
	}
}

func meterColor(level string) string {
	switch level {
	case "error":
		return "rose"
	case "warn":
		return "amber"
	default:
		return "sky"
	}
}

func (p *Page) meterFor(part string) domain.SystemMeter {
	if idx := slices.IndexFunc(p.view.Meters, func(m domain.SystemMeter) bool { return m.Part == part }); idx >= 0 {
		return p.view.Meters[idx]
	}
	return domain.SystemMeter{Part: part, Name: partName(part)}
}

func (p *Page) aboutPart(s page.Snapshot) *page.About {
	part := parts[p.part]
	m := p.meterFor(part)
	line, tone := cmp.Or(m.Note, "not known yet"), meterColor(m.Level)
	if p.err != "" {
		line, tone = p.err, "rose"
	} else if !p.loaded {
		line, tone = "Measuring…", "muted"
	}
	a := &page.About{Title: cmp.Or(m.Name, partName(part)), Line: line, Color: tone}
	if m.Known {
		a.Facts = append(a.Facts, [2]string{"Usage", fmt.Sprintf("%.0f%%", m.Percent)})
	}
	total := len(p.view.Of(part))
	if p.canOnly {
		a.Facts = append(a.Facts, [2]string{"Rows", fmt.Sprintf("%d actionable of %d", len(p.rows), total)})
		a.Facts = append(a.Facts, [2]string{"Filter", "only what can go"})
	} else {
		a.Facts = append(a.Facts, [2]string{"Rows", strconv.Itoa(total)})
		a.Facts = append(a.Facts, [2]string{"Filter", "all"})
	}
	if p.view.Sizing {
		a.Facts = append(a.Facts, [2]string{"Disk", "measuring…"})
	}
	if len(p.view.Problems) > 0 {
		a.Facts = append(a.Facts, [2]string{"Note", p.view.Problems[0]})
	}
	addSystemKey(a, s, "in", "l", "rows")
	addSystemKey(a, s, "filter", "f", "toggle filter")
	addSystemKey(a, s, "measure", "r", "measure again")
	return a
}

func (p *Page) aboutRow(r domain.SystemRow, s page.Snapshot) *page.About {
	part, disk := parts[p.part], parts[p.part] == domain.PartDisk
	now := time.Time{}
	if s != nil {
		now = s.Now()
	}
	line := cmp.Or(r.Safety, "keep")
	if r.Reason != "" {
		line += " · " + r.Reason
	}
	a := &page.About{Title: cmp.Or(r.Name, r.ID), Line: line, Color: safetyColor(r.Safety)}
	fact := func(name, val string) {
		if val != "" {
			a.Facts = append(a.Facts, [2]string{name, val})
		}
	}
	fact("Part", partName(part))
	fact("Purpose", r.Purpose)
	fact("Belongs", r.Belongs)
	if r.PID > 0 {
		fact("PID", strconv.Itoa(r.PID))
		fact("CPU", domain.SystemPercent(r.CPU))
		mem := domain.SystemSize(r.Bytes)
		if r.Count() > 0 {
			mem += fmt.Sprintf(" (%s own, +%d)", domain.SystemSize(r.OwnBytes), r.Count())
		}
		fact("Memory", mem)
		if age := domain.AgeSince(r.Started, now); age != "" {
			fact("Runs", age)
		}
	} else {
		if disk && r.Measured.IsZero() {
			fact("Size", "measuring…")
		} else if r.Bytes > 0 {
			fact("Size", domain.SystemSize(r.Bytes))
		}
		if part == domain.PartCPU && r.CPU > 0 {
			fact("CPU", domain.SystemPercent(r.CPU))
		}
		if age := domain.AgeSince(r.Used, now); age != "" {
			fact("Used", age)
		}
		if age := domain.AgeSince(r.Measured, now); age != "" {
			fact("Measured", strings.Replace(age+" ago", "now ago", "just now", 1))
		}
	}
	if r.PaneID != "" && s != nil {
		fact("Pane", cmp.Or(s.PaneTitle(r.PaneID), r.PaneID))
	}
	if n := len(r.Paths); n > 0 {
		pathStr := domain.ShortCwd(r.Paths[0])
		if n > 1 {
			pathStr += fmt.Sprintf(" (+%d more)", n-1)
		}
		fact("Path", pathStr)
	}
	fact("Loses", r.Loses)
	if len(r.Verbs) > 0 {
		fact("Actions", strings.Join(r.Verbs, ", "))
	}

	if len(r.Children) > 0 {
		addSystemKey(a, s, "fold", "enter", "open or close")
	}
	switch {
	case r.Offers(domain.SystemKill):
		addSystemKey(a, s, "act", "x", "end by force")
	case r.Offers(domain.SystemStop):
		addSystemKey(a, s, "act", "x", "stop")
	case r.Offers(domain.SystemAllow):
		addSystemKey(a, s, "act", "x", "look and allow")
	case r.Offers(domain.SystemFree):
		addSystemKey(a, s, "act", "x", "free")
	}
	if r.Offers(domain.SystemRevoke) {
		addSystemKey(a, s, "trim", "t r", "revoke")
	} else if r.Offers(domain.SystemTrim) {
		addSystemKey(a, s, "trim", "t r", "trim")
	}
	if r.PaneID != "" {
		addSystemKey(a, s, "pane", "a", "open pane")
	}
	addSystemKey(a, s, "filter", "f", "toggle filter")
	addSystemKey(a, s, "measure", "r", "measure again")
	addSystemKey(a, s, "out", "h", "parts")
	return a
}

func (p *Page) aboutEmpty(s page.Snapshot) *page.About {
	part := parts[p.part]
	line, tone := "Nothing to show here", "muted"
	switch {
	case p.err != "":
		line, tone = p.err, "rose"
	case !p.loaded:
		line = "Measuring…"
	case p.canOnly:
		line = "No actionable rows in " + partName(part)
	}
	a := &page.About{Title: "System · " + partName(part), Line: line, Color: tone}
	if p.canOnly {
		a.Facts = append(a.Facts, [2]string{"Filter", "only what can go"})
	}
	addSystemKey(a, s, "filter", "f", "show all")
	addSystemKey(a, s, "measure", "r", "measure again")
	addSystemKey(a, s, "out", "h", "parts")
	return a
}

func addSystemKey(a *page.About, s page.Snapshot, cmd, fallback, label string) {
	if k := page.CommandKey(s, "system", cmd, 0, fallback); k != "" {
		a.Keys = append(a.Keys, [2]string{k, label})
	}
}
