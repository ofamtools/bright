package focus

import (
	_ "embed"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dispatched"
)

//go:embed pager.txt
var pagerFormat string

func pageSize(s page.Snapshot) int {
	for r := range s.Records("setting") {
		if r.ID == "ui.focus_page_size" {
			if n := r.IntProp("value"); n >= 0 {
				return n
			}
			break
		}
	}
	return 50
}

// Keep the source list separate from the host's reading. Resizing, moving
// the cursor, opening an inset and paging all reuse the same matches.
func (p *Page) refreshMatches(s page.Snapshot) {
	mode := s.FilterMode("*")
	query := s.Search()
	criteria := fmt.Sprintf("%d|%q|%q", p.filter, query, mode.ID)
	if p.criteria != "" && criteria != p.criteria {
		p.pageAt = 0
		p.host.Reset()
	}
	p.criteria = criteria
	var b strings.Builder
	fmt.Fprintf(&b, "%s|%d|%d|%t|%t", criteria, s.Version(), s.Epoch(),
		settingBool(s, "ui.artifacts_by_kind", true), dispatched.Enabled(s))
	if p.filter == showAll || p.filter == showUnread {
		for lp := range s.LivePanes() {
			fmt.Fprintf(&b, "|%q:%q:%q:%q:%q:%q:%t", lp.ID, lp.Title(), lp.StringProp("runStatus"),
				lp.StringProp("termStatus"), lp.StringProp("taskId"), lp.StringProp("harness"), lp.BoolProp("alive"))
		}
	}
	if key := b.String(); key != p.sourceStamp {
		p.sourceStamp = key
		p.countsDate = ""
		p.matches = items(p.filter, s)
		p.workspaceEmpty = len(p.matches) == 0 && query == "" && (p.filter == showAll || p.filter == showUnread || len(items(showAll, s)) == 0)
		if query != "" && !mode.KeepsRows() {
			matcher := domain.CompileFilterMode(mode, query)
			p.matches = slices.DeleteFunc(p.matches, func(it item) bool {
				_, found := matcher.MatchRecord(it.record, "title")
				return !found
			})
		}
	}
	p.size = pageSize(s)
	if p.size == 0 {
		p.size = max(1, len(p.matches))
	}
	p.pageAt = min(max(0, p.pageAt), p.pageCount()-1)
}

func (p *Page) pageCount() int { return 1 + max(0, len(p.matches)-1)/p.size }

func (p *Page) indicator() string {
	return fmt.Sprintf(strings.TrimSpace(pagerFormat), p.pageAt+1, p.pageCount(), len(p.matches))
}

func (p *Page) turnTo(at int) {
	at = min(max(0, at), p.pageCount()-1)
	if at != p.pageAt {
		p.pageAt = at
		p.filterBar, p.filterInside = false, false
		p.host.Reset()
	}
}

func (p *Page) pager(in page.Command) []page.Effect {
	if p.pageCount() <= 1 {
		return nil
	}
	if in.N != 0 {
		p.turnTo(p.pageAt + in.N)
	} else if in.Arg != "" {
		if n, err := strconv.Atoi(in.Arg); err == nil && n > 0 {
			p.turnTo(n - 1)
		}
	} else {
		pick := page.Pick{Title: p.indicator(), Arg: "pager"}
		for i := range p.pageCount() {
			n := strconv.Itoa(i + 1)
			pick.Choices = append(pick.Choices, page.Choice{ID: n, Label: n, Detail: p.matches[i*p.size].record.StringProp("title")})
		}
		return []page.Effect{pick}
	}
	return nil
}
