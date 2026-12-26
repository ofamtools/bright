package files

import (
	"cmp"
	"os"
	"path/filepath"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

const (
	settingPageDefaultView  = "ui.files_page_default_view"
	settingModalDefaultView = "ui.files_modal_default_view"
	settingTrackMarks       = "files.track_marks"
)

func activeScopeProjectID(s page.Snapshot) string {
	sc, ok := page.ActiveScope(s)
	if !ok || sc.IsEmpty() || len(sc.ProjectIDs) == 0 {
		return ""
	}
	return strings.TrimSpace(sc.ProjectIDs[0])
}

// scopeRoot is a validated filesystem root directory resolved from the active
// workspace scope (e.g. a bound project's cwd/path or a bound task's cwd).
type scopeRoot struct {
	dir   string
	label string
}

func (r scopeRoot) Dir() string   { return r.dir }
func (r scopeRoot) Label() string { return r.label }

func settingText(s page.Snapshot, id string) string {
	if s == nil {
		return ""
	}
	for rec := range s.Records("setting") {
		if rec.ID == id {
			return strings.TrimSpace(domain.FormatValue(rec.Props["value"]))
		}
	}
	return ""
}

func protoIndexByID(raw string) (int, bool) {
	id := strings.ToLower(strings.TrimSpace(raw))
	if id == "" {
		return 0, false
	}
	for i, m := range prototypes {
		if m.id == id || m.num == id {
			return i, true
		}
	}
	return 0, false
}

// scopeBadgeColor returns a crisp, non-Focus semantic color for the active Scope chip.
func scopeBadgeColor(sc domain.ScopeSpec, pal render.Palette) vt.Color {
	col := pal.SemanticColor(cmp.Or(sc.Color, domain.DefaultScopeColor))
	if col == pal.Focus || col.IsDefault() {
		return pal.Violet
	}
	return col
}

// resolveScopeRoots extracts validated existing directories from the active
// workspace scope's bound projects (cwd/path/dirs + linked dir records), bound
// tasks (cwd/path + linked projects), and bound panes (cwd).
func resolveScopeRoots(s page.Snapshot) (domain.ScopeSpec, []scopeRoot, bool) {
	sc, ok := page.ActiveScope(s)
	if !ok || sc.IsEmpty() {
		return domain.ScopeSpec{}, nil, false
	}

	seen := map[string]bool{}
	var roots []scopeRoot
	addCandidate := func(raw, label string) {
		resolved := domain.ResolveCwd(raw)
		if resolved == "" {
			return
		}
		cleaned := filepath.Clean(resolved)
		if seen[cleaned] {
			return
		}
		info, err := os.Stat(cleaned)
		if err != nil || !info.IsDir() {
			return
		}
		seen[cleaned] = true
		if strings.TrimSpace(label) == "" {
			label = filepath.Base(cleaned)
		}
		roots = append(roots, scopeRoot{dir: cleaned, label: label})
	}

	addFromRecord := func(rec domain.Record, fallbackLabel string) {
		lbl := cmp.Or(strings.TrimSpace(rec.Title()), fallbackLabel)
		addCandidate(rec.StringProp("cwd"), lbl)
		addCandidate(rec.StringProp("path"), lbl)
		for _, d := range parseDirList(rec.Props["dirs"]) {
			addCandidate(d, lbl)
		}
	}

	findRecord := func(kind, id string) (domain.Record, bool) {
		if rec, found := s.Record(domain.Ref{Kind: kind, ID: id}); found {
			return rec, true
		}
		for _, rec := range s.Latest(kind, 200) {
			if rec.ID == id {
				return rec, true
			}
		}
		return domain.Record{}, false
	}

	// 1. Bound projects: cwd, path, dirs, and linked `dir` records.
	projSet := map[string]string{}
	for _, pid := range sc.ProjectIDs {
		if rec, found := findRecord("project", pid); found {
			lbl := cmp.Or(strings.TrimSpace(rec.Title()), pid)
			projSet[pid] = lbl
			addFromRecord(rec, lbl)
		} else {
			projSet[pid] = pid
		}
	}
	if len(projSet) > 0 {
		for rec := range s.Records("dir") {
			if lbl, match := projSet[strings.TrimSpace(rec.StringProp("projectId"))]; match {
				addCandidate(rec.StringProp("path"), cmp.Or(strings.TrimSpace(rec.Title()), lbl))
			}
		}
	}

	// 2. Bound tasks: cwd, path, and any project they belong to.
	for _, tid := range sc.TaskIDs {
		rec, found := findRecord("task", tid)
		if !found {
			for tRec := range s.Records("task") {
				if tRec.ID == tid {
					rec, found = tRec, true
					break
				}
			}
		}
		if !found {
			continue
		}
		addFromRecord(rec, tid)
		if pid := strings.TrimSpace(rec.StringProp("projectId")); pid != "" {
			if proj, ok := findRecord("project", pid); ok {
				addFromRecord(proj, pid)
			}
		}
		for _, proj := range s.Projects(rec.Ref()) {
			addFromRecord(proj, proj.ID)
		}
	}

	// 3. Bound panes: cwd.
	for _, paneID := range sc.AllPaneIDs() {
		if rec, found := findRecord("pane", paneID); found {
			addCandidate(rec.StringProp("cwd"), cmp.Or(strings.TrimSpace(rec.Title()), paneID))
		}
	}

	return sc, roots, true
}

func parseDirList(raw any) []string {
	if raw == nil {
		return nil
	}
	switch v := raw.(type) {
	case []string:
		return v
	case []any:
		out := make([]string, 0, len(v))
		for _, it := range v {
			if s := strings.TrimSpace(domain.FormatValue(it)); s != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		if strings.TrimSpace(v) == "" {
			return nil
		}
		return strings.Split(v, ",")
	default:
		return nil
	}
}
