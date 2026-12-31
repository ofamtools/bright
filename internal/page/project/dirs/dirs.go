// Package dirs classifies project directories (base git repo/worktree roots vs sparse
// sub-directories) and builds project-level Patch effects for directory and context curation.
package dirs

import (
	"cmp"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// SettingPageSize controls how many ref-pill items render per section page on Project Show.
const SettingPageSize = "ui.project_page_size"

const defaultPageSize = 10

// PageSize reads ui.project_page_size from Snapshot (default 10, minimum 1).
func PageSize(s page.Snapshot) int {
	if s == nil {
		return defaultPageSize
	}
	rec, ok := s.Record(domain.Ref{Kind: "setting", ID: SettingPageSize})
	if !ok {
		return defaultPageSize
	}
	switch v := rec.Props["value"].(type) {
	case int:
		return max(1, v)
	case int64:
		return max(1, int(v))
	case float64:
		return max(1, int(v))
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > 0 {
			return n
		}
	}
	return defaultPageSize
}

// StringListProp reads a JSON array (or comma-separated string) property as deduplicated strings.
func StringListProp(rec domain.Record, key string) []string {
	raw, ok := rec.Props[key]
	if !ok || raw == nil {
		return nil
	}
	var vals []string
	switch v := raw.(type) {
	case []string:
		vals = v
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok {
				vals = append(vals, s)
			}
		}
	case string:
		vals = strings.Split(v, ",")
	}
	var out []string
	seen := map[string]bool{}
	for _, s := range vals {
		if s = strings.TrimSpace(s); s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func cleanPath(p string) string {
	if p = strings.TrimSpace(p); p == "" {
		return ""
	}
	return filepath.Clean(p)
}

func isSubPath(child, parent string) bool {
	child, parent = cleanPath(child), cleanPath(parent)
	if child == "" || parent == "" || child == parent {
		return false
	}
	sep := string(filepath.Separator)
	if !strings.HasSuffix(parent, sep) {
		parent += sep
	}
	return strings.HasPrefix(child, parent)
}

// Entry is one directory associated with a project, classified as base or sparse.
type Entry struct {
	path          string
	record        domain.Record
	hasRec        bool
	isBase, isCWD bool
}

func (d Entry) Path() string          { return d.path }
func (d Entry) Record() domain.Record { return d.record }
func (d Entry) HasRecord() bool       { return d.hasRec }
func (d Entry) IsBase() bool          { return d.isBase }
func (d Entry) IsCWD() bool           { return d.isCWD }

// attach keeps the first record that is known for the directory.
func (d *Entry) attach(rec *domain.Record) {
	if rec != nil && !d.hasRec {
		d.record, d.hasRec = *rec, true
	}
}

// classify marks the directory as base or as sparse.
func (d *Entry) classify(base bool) { d.isBase = base }

// compare puts the project's cwd first, and the rest in the order of their paths.
func (d Entry) compare(o Entry) int {
	if d.isCWD != o.isCWD {
		if d.isCWD {
			return -1
		}
		return 1
	}
	return cmp.Compare(d.path, o.path)
}

// Label returns a readable display label for the directory pill.
func (d Entry) Label() string {
	if d.hasRec {
		if t := strings.TrimSpace(d.record.Title()); t != "" && t != d.path {
			return t + " · " + ShortPath(d.path)
		}
	}
	return ShortPath(d.path)
}

// ShortPath shortens deep paths to their trailing two segments.
func ShortPath(p string) string {
	parts := strings.Split(filepath.ToSlash(p), "/")
	if len(parts) <= 3 {
		return p
	}
	return "…/" + strings.Join(parts[len(parts)-2:], "/")
}

// Classify separates project directories into base (repo/worktree roots preferred for agents)
// and sparse (nested sub-directories / sparse targets).
func Classify(proj domain.Record, dirRecs []domain.Record) (base, sparse []Entry) {
	cwd := cleanPath(proj.StringProp("cwd"))
	expBase, expSparse := map[string]bool{}, map[string]bool{}
	for _, p := range StringListProp(proj, "baseDirs") {
		if cp := cleanPath(p); cp != "" {
			expBase[cp] = true
		}
	}
	for _, p := range StringListProp(proj, "sparseDirs") {
		if cp := cleanPath(p); cp != "" && !expBase[cp] {
			expSparse[cp] = true
		}
	}

	byPath := map[string]*Entry{}
	var order []string
	add := func(raw string, rec *domain.Record) {
		cp := cleanPath(raw)
		if cp == "" {
			return
		}
		e, ok := byPath[cp]
		if !ok {
			e = &Entry{path: cp, isCWD: cp == cwd}
			byPath[cp] = e
			order = append(order, cp)
		}
		e.attach(rec)
	}
	add(cwd, nil)
	for _, key := range []string{"baseDirs", "sparseDirs", "dirs"} {
		for _, p := range StringListProp(proj, key) {
			add(p, nil)
		}
	}
	for i := range dirRecs {
		r := dirRecs[i]
		add(cmp.Or(strings.TrimSpace(r.StringProp("path")), strings.TrimSpace(r.Title())), &r)
	}

	for _, cp := range order {
		e := byPath[cp]
		switch {
		case expBase[cp] || (!expSparse[cp] && e.IsCWD()):
			e.classify(true)
		case expSparse[cp]:
			e.classify(false)
		default:
			e.classify(!slices.ContainsFunc(order, func(other string) bool { return isSubPath(cp, other) }))
		}
		if e.IsBase() {
			base = append(base, *e)
		} else {
			sparse = append(sparse, *e)
		}
	}
	slices.SortStableFunc(base, Entry.compare)
	slices.SortStableFunc(sparse, func(a, b Entry) int { return cmp.Compare(a.Path(), b.Path()) })
	return base, sparse
}

// TogglePatch moves targetPath between baseDirs and sparseDirs via page.Patch.
func TogglePatch(proj domain.Record, targetPath string, base, sparse []Entry) []page.Effect {
	cp := cleanPath(targetPath)
	if proj.ID == "" || cp == "" {
		return nil
	}
	var nextBase, nextSparse []string
	becameBase := false
	for _, d := range base {
		if d.Path() == cp {
			nextSparse = append(nextSparse, d.Path())
		} else {
			nextBase = append(nextBase, d.Path())
		}
	}
	for _, d := range sparse {
		if d.Path() == cp {
			nextBase, becameBase = append(nextBase, d.Path()), true
		} else {
			nextSparse = append(nextSparse, d.Path())
		}
	}
	if !slices.Contains(nextBase, cp) && !slices.Contains(nextSparse, cp) {
		nextBase, becameBase = append(nextBase, cp), true
	}
	kind := "sparse"
	if becameBase {
		kind = "base (preferred for agents)"
	}
	return []page.Effect{
		page.Patch{Ref: proj.Ref(), Props: map[string]any{"baseDirs": nextBase, "sparseDirs": nextSparse}, Status: true},
		page.Status{Text: "Classified " + ShortPath(cp) + " as " + kind},
	}
}

// SetCWDPatch promotes targetPath to project.cwd and keeps it in baseDirs.
func SetCWDPatch(proj domain.Record, targetPath string, base, sparse []Entry) []page.Effect {
	cp := cleanPath(targetPath)
	if proj.ID == "" || cp == "" {
		return nil
	}
	var nextBase, nextSparse []string
	for _, d := range base {
		nextBase = append(nextBase, d.Path())
	}
	for _, d := range sparse {
		if d.Path() != cp {
			nextSparse = append(nextSparse, d.Path())
		}
	}
	if !slices.Contains(nextBase, cp) {
		nextBase = append([]string{cp}, nextBase...)
	}
	return []page.Effect{
		page.Patch{Ref: proj.Ref(), Props: map[string]any{"cwd": cp, "baseDirs": nextBase, "sparseDirs": nextSparse}, Status: true},
		page.Status{Text: "Primary agent CWD set to " + ShortPath(cp)},
	}
}

// ToggleOfficialPatch promotes ref to project.officialContext (or demotes it if already official).
func ToggleOfficialPatch(proj domain.Record, ref domain.Ref) []page.Effect {
	if proj.ID == "" || ref.IsZero() {
		return nil
	}
	tok := ref.String()
	off := StringListProp(proj, "officialContext")
	dis := slices.DeleteFunc(StringListProp(proj, "dismissedContext"), func(s string) bool { return s == tok })
	if slices.Contains(off, tok) {
		off = slices.DeleteFunc(off, func(s string) bool { return s == tok })
		return []page.Effect{
			page.Patch{Ref: proj.Ref(), Props: map[string]any{"officialContext": off, "dismissedContext": dis}, Status: true},
			page.Status{Text: "Moved back to Suggested context"},
		}
	}
	off = append(off, tok)
	return []page.Effect{
		page.Patch{Ref: proj.Ref(), Props: map[string]any{"officialContext": off, "dismissedContext": dis}, Status: true},
		page.Status{Text: "Promoted to Official project context"},
	}
}

// DismissContextPatch adds ref to project.dismissedContext and removes it from officialContext.
func DismissContextPatch(proj domain.Record, ref domain.Ref) []page.Effect {
	if proj.ID == "" || ref.IsZero() {
		return nil
	}
	tok := ref.String()
	off := slices.DeleteFunc(StringListProp(proj, "officialContext"), func(s string) bool { return s == tok })
	dis := StringListProp(proj, "dismissedContext")
	if !slices.Contains(dis, tok) {
		dis = append(dis, tok)
	}
	return []page.Effect{
		page.Patch{Ref: proj.Ref(), Props: map[string]any{"officialContext": off, "dismissedContext": dis}, Status: true},
		page.Status{Text: "Dismissed from suggested context"},
	}
}

// RestoreContextPatch removes ref from project.dismissedContext.
func RestoreContextPatch(proj domain.Record, ref domain.Ref) []page.Effect {
	if proj.ID == "" || ref.IsZero() {
		return nil
	}
	tok := ref.String()
	dis := slices.DeleteFunc(StringListProp(proj, "dismissedContext"), func(s string) bool { return s == tok })
	return []page.Effect{
		page.Patch{Ref: proj.Ref(), Props: map[string]any{"dismissedContext": dis}, Status: true},
		page.Status{Text: "Restored item to project suggestions"},
	}
}

var (
	shortKinds  = map[string]string{"context": "Context", "document": "Doc", "code_file": "Code", "link": "Link", "snippet": "Snippet", "page": "Page", "pr": "PR", "artifact": "Artifact", "file": "File", "image": "Image", "dir": "Dir", "task": "Task", "pane": "Pane", "lane": "Lane"}
	pluralKinds = map[string]string{"context": "Context", "document": "Documents", "code_file": "Code Files", "link": "Links", "snippet": "Snippets", "page": "Pages", "pr": "Pull Requests", "artifact": "Artifacts", "file": "Files", "image": "Images", "dir": "Directories", "task": "Tasks", "pane": "Panes", "lane": "Lanes"}
)

// ShortKind returns the concise human noun label for ref pills and filter chips.
func ShortKind(kind string) string { return cmp.Or(shortKinds[kind], domain.HumanKind(kind)) }

// PluralKind returns the plural human heading label for grouped project sections.
func PluralKind(kind string) string { return cmp.Or(pluralKinds[kind], domain.HumanKind(kind)) }

// ToSet converts a string slice to a lookup set.
func ToSet(items []string) map[string]bool {
	out := make(map[string]bool, len(items))
	for _, s := range items {
		out[s] = true
	}
	return out
}

// IntProp parses an integer-like property on rec, returning 0 if unset or invalid.
func IntProp(rec domain.Record, key string) int {
	switch v := rec.Props[key].(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(v))
		return n
	}
	return 0
}
