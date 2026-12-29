package domain

import (
	"cmp"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// StageTitle formats a process stage identifier as a human heading.
func StageTitle(s string) string {
	words := strings.FieldsFunc(s, func(r rune) bool { return r == '_' || r == '-' || r == ' ' })
	for i, w := range words {
		r, n := utf8.DecodeRuneInString(w)
		words[i] = strings.ToUpper(string(r)) + strings.ToLower(w[n:])
	}
	return strings.Join(words, " ")
}

func WorkGroupTitle(g WorkGroup) string {
	if stage, ok := g.StageName(); ok {
		return StageTitle(stage)
	}
	switch g {
	case WorkNow:
		return "Working now"
	case WorkIssues:
		return "Open Issues"
	case WorkPlanned:
		return "Planned"
	case WorkNobody:
		return "Open, but no agent on it"
	}
	return "Done in the last day"
}

func (b WorkBoard) Heading(g WorkGroup) string {
	if shown := len(b.Group(g)); g == WorkDone && b.DoneMore > 0 {
		return fmt.Sprintf("%s (%d of %d)", WorkGroupTitle(g), shown, shown+b.DoneMore)
	}
	return WorkGroupTitle(g)
}

func (r ReleaseTurn) Text(now time.Time) string {
	if !r.Held() {
		return "free"
	}
	s := cmp.Or(r.Pane, r.PaneID)
	if !r.PaneOpen {
		s += " (pane closed)"
	}
	switch age := AgeSince(r.Since, now); age {
	case "":
		s += " has it"
	case "now":
		s += " has just taken it"
	default:
		s += " has had it for " + age
	}
	if r.Version != "" {
		s += ", to release " + r.Version
	}
	return s
}

func (w WorkItem) FilesText() string {
	switch {
	case w.Group == WorkDone || w.Group == WorkIssues:
		return ""
	case w.ChangedN > 0:
		return fmt.Sprint(w.ChangedN)
	case len(w.Declared) > 0:
		return fmt.Sprintf("%d planned", len(w.Declared))
	}
	return "-"
}

func (w WorkItem) OverlapText() string {
	if len(w.Overlaps) == 0 {
		return ""
	}
	s := w.Overlaps[0].Label()
	if n := len(w.Overlaps) - 1; n > 0 {
		s += fmt.Sprintf(" +%d", n)
	}
	return s
}

func (o WorkOverlap) Label() string {
	name := o.Name
	if o.With.Kind != "lane" {
		name = o.Who
	}
	if o.SameFolder {
		return "same folder: " + name
	}
	return fmt.Sprintf("%d: %s", o.FilesN, name)
}

func (o WorkOverlap) Sentence() string {
	who := o.Who
	if o.With.Kind == "lane" {
		who += fmt.Sprintf(" (%q, %s)", o.Name, o.With)
	}
	if o.SameFolder {
		return "you work in the same folder as " + who
	}
	return "you and " + who + " both touch " + SomeFiles(o.Files, o.FilesN)
}

func CountFiles(n int) string {
	if n == 1 {
		return "1 file"
	}
	return fmt.Sprintf("%d files", n)
}

func SomeFiles(files []string, total int) string {
	n := min(5, len(files))
	s := strings.Join(files[:n], ", ")
	if total > n {
		s += fmt.Sprintf(" and %d more", total-n)
	}
	return s
}

func (b WorkBoard) Table() string { return b.Lines(0) }

func (b WorkBoard) Lines(limit int) string {
	b = b.ShortDone()
	var out strings.Builder
	fmt.Fprintf(&out, "%s, release turn: %s\n", b.Repo, b.Release.Text(b.ReadAt))
	if len(b.Items) == 0 {
		out.WriteString("Nobody works in this repo.\n")
		return out.String()
	}
	header := []string{"WHO", "WHAT", "STATUS", "BRANCH", "FILES", "OVERLAP", "AGE", "RECORD"}
	most := []int{20, 34, 9, 26, 10, 30, 4, 40}
	rows, groups := [][]string{header}, []WorkGroup{""}
	hidden := 0
	for _, it := range b.Items {
		if limit > 0 && len(rows) > limit {
			hidden++
			continue
		}
		name := strings.Repeat("  ", it.Depth) + it.Name()
		if it.Parent != "" {
			name = shorten(name, 20) + " (in " + it.Parent + ")"
		}
		rows = append(rows, []string{it.Who(), name, it.State(), cmp.Or(it.Branch, "-"), it.FilesText(), it.OverlapText(), AgeSince(it.UpdatedAt, b.ReadAt), it.Ref().String()})
		groups = append(groups, it.Group)
	}
	width := make([]int, len(header))
	for _, row := range rows {
		for i := range row {
			row[i] = shorten(row[i], most[i])
			width[i] = max(width[i], utf8.RuneCountInString(row[i]))
		}
	}
	for i, row := range rows {
		if i > 0 && groups[i] != groups[i-1] {
			fmt.Fprintf(&out, "\n%s\n", b.Heading(groups[i]))
		}
		line := ""
		for c, cell := range row {
			line += cell + strings.Repeat(" ", width[c]-utf8.RuneCountInString(cell)+2)
		}
		out.WriteString("  " + strings.TrimRight(line, " ") + "\n")
	}
	if hidden > 0 {
		fmt.Fprintf(&out, "  and %d more\n", hidden+b.DoneMore)
	}
	return out.String()
}

func shorten(s string, limit int) string {
	indent := s[:len(s)-len(strings.TrimLeft(s, " "))]
	s = indent + strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > limit {
		return string(r[:limit-1]) + "…"
	}
	return s
}
