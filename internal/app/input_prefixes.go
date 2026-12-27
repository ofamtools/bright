package app

import (
	"cmp"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/render"
	"bright/internal/vt"
)

// prefixItem is one completion candidate shown in the floating universal prefix popup.
type prefixItem struct {
	label        string
	insert       string
	badge        string
	detail       string
	color        string
	asAttachment bool
	isDir        bool
}

// inputPrefixState holds strictly encapsulated state for universal @ / $ # prefix
// autocomplete across all Bright textboxes. Zero exported fields.
type inputPrefixState struct {
	active         bool
	dismissedToken string
	match          domain.InputPrefixMatch
	items          []prefixItem
	idx            int
}

func newInputPrefixState() *inputPrefixState { return &inputPrefixState{} }

func (s *inputPrefixState) isActive() bool { return s != nil && s.active && len(s.items) > 0 }

func (s *inputPrefixState) close() {
	if s == nil {
		return
	}
	s.active = false
	s.items = nil
	s.idx = 0
}

func (s *inputPrefixState) dismiss() {
	if s == nil {
		return
	}
	s.dismissedToken = prefixTokenKey(s.match)
	s.close()
}

func (s *inputPrefixState) clearDismissed() {
	if s != nil {
		s.dismissedToken = ""
	}
}

func (s *inputPrefixState) isDismissed(m domain.InputPrefixMatch) bool {
	return s != nil && s.dismissedToken == prefixTokenKey(m)
}

func (s *inputPrefixState) move(delta int) {
	if s == nil || len(s.items) == 0 {
		return
	}
	n := len(s.items)
	s.idx = ((s.idx+delta)%n + n) % n
}

func (s *inputPrefixState) selected() (prefixItem, bool) {
	if s == nil || !s.active || len(s.items) == 0 {
		return prefixItem{}, false
	}
	return s.items[clampIdx(s.idx, len(s.items))], true
}

func (s *inputPrefixState) currentMatch() domain.InputPrefixMatch {
	if s == nil {
		return domain.InputPrefixMatch{}
	}
	return s.match
}

func (s *inputPrefixState) snapshot() (domain.InputPrefixMatch, []prefixItem, int, bool) {
	if s == nil || !s.active || len(s.items) == 0 {
		return domain.InputPrefixMatch{}, nil, 0, false
	}
	return s.match, s.items, clampIdx(s.idx, len(s.items)), true
}

func (s *inputPrefixState) openWith(m domain.InputPrefixMatch, items []prefixItem) {
	if s == nil {
		return
	}
	if len(items) == 0 {
		s.close()
		return
	}
	prevLabel := ""
	if s.active && len(s.items) > 0 {
		prevLabel = s.items[clampIdx(s.idx, len(s.items))].label
	}
	s.active = true
	s.match = m
	s.items = items
	s.idx = 0
	if prevLabel != "" {
		for i, it := range items {
			if it.label == prevLabel {
				s.idx = i
				break
			}
		}
	}
}

func prefixTokenKey(m domain.InputPrefixMatch) string {
	return fmt.Sprintf("%s:%d:%s", m.Kind, m.StartRune, m.Query)
}

func (a *App) inputPrefixesEnabled() bool {
	return a.settingBool("ui.input_prefixes", true)
}

func (a *App) closeInputPrefixPopup() {
	if a.prefixes != nil {
		a.prefixes.close()
	}
}

// syncInputPrefixPopup inspects the active insert-mode textbox and opens, updates, or
// closes the universal @ / $ # autocomplete popup.
func (a *App) syncInputPrefixPopup() {
	if a.prefixes == nil {
		a.prefixes = newInputPrefixState()
	}
	if !a.inputPrefixesEnabled() {
		a.prefixes.close()
		return
	}
	tgt, ok := a.activeTextTarget(false)
	if !ok || !tgt.isInsert() {
		a.prefixes.close()
		return
	}
	m, found := tgt.tokenPrefixBeforeCaret()
	if !found {
		a.prefixes.clearDismissed()
		a.prefixes.close()
		return
	}
	if a.prefixes.isDismissed(m) {
		a.prefixes.close()
		return
	}
	items := a.prefixCandidates(m)
	if len(items) == 0 {
		a.prefixes.close()
		return
	}
	a.prefixes.openWith(m, items)
}

// handleInputPrefixKey intercepts navigation, acceptance, and dismissal keys while the
// floating prefix autocomplete popup is visible.
func (a *App) handleInputPrefixKey(k keymap.Key) bool {
	if a.prefixes == nil || !a.prefixes.isActive() {
		return false
	}
	// If user left insert mode or target vanished, silently close popup.
	tgt, ok := a.activeTextTarget(false)
	if !ok || !tgt.isInsert() {
		a.prefixes.close()
		return false
	}
	switch k.Name {
	case "down", "ctrl+n":
		a.prefixes.move(1)
		return true
	case "up", "ctrl+p":
		a.prefixes.move(-1)
		return true
	case "esc":
		a.prefixes.dismiss()
		return true
	case "tab":
		a.acceptInputPrefixItem(tgt, true)
		return true
	case "enter":
		if a.ui.isPasting() {
			a.prefixes.close()
			return false
		}
		a.acceptInputPrefixItem(tgt, false)
		return true
	}
	return false
}

func (a *App) acceptInputPrefixItem(tgt textTarget, drillDir bool) {
	item, ok := a.prefixes.selected()
	if !ok {
		a.prefixes.close()
		return
	}
	m := a.prefixes.currentMatch()
	if item.isDir && drillDir && m.Kind == domain.PrefixPath {
		dirToken := "@" + strings.TrimRight(item.insert, string(filepath.Separator)) + string(filepath.Separator)
		tgt.replaceToken(m.TokenLen, dirToken, false)
		a.prefixes.clearDismissed()
		a.syncInputPrefixPopup()
		return
	}
	a.prefixes.close()
	a.prefixes.clearDismissed()
	if item.asAttachment {
		tgt.replaceToken(m.TokenLen, item.insert, true)
	} else {
		ins := item.insert
		if !strings.HasSuffix(ins, " ") {
			ins += " "
		}
		tgt.replaceToken(m.TokenLen, ins, false)
	}
	a.setStatus(fmt.Sprintf("Inserted %s (%s)", item.label, item.badge), false)
}

func (a *App) prefixCandidates(m domain.InputPrefixMatch) []prefixItem {
	switch m.Kind {
	case domain.PrefixPath:
		return a.pathPrefixCandidates(m.Query)
	case domain.PrefixCommand:
		return a.commandPrefixCandidates(m.Query)
	case domain.PrefixSkill:
		return a.skillPrefixCandidates(m.Query)
	case domain.PrefixTag:
		return a.tagPrefixCandidates(m.Query)
	default:
		return nil
	}
}

func (a *App) workspaceSearchDirs() []string {
	var dirs []string
	seen := map[string]bool{}
	add := func(raw string) {
		clean := domain.CleanFSPath(raw)
		if clean == "" || seen[clean] {
			return
		}
		if info, err := os.Stat(clean); err == nil && info.IsDir() {
			seen[clean] = true
			dirs = append(dirs, clean)
		}
	}
	if pid := a.activeProjectID(); pid != "" && a.store != nil {
		if proj, err := a.store.Get(a.ctxBG(), domain.Ref{Kind: "project", ID: pid}); err == nil {
			add(proj.StringProp("dir"))
			add(proj.StringProp("path"))
			add(proj.StringProp("cwd"))
		}
		for _, d := range a.latestRecords("dir", 60) {
			if d.StringProp("projectId") == pid {
				add(d.StringProp("path"))
			}
		}
	}
	if wd, err := os.Getwd(); err == nil {
		add(wd)
	}
	return dirs
}

func (a *App) pathPrefixCandidates(query string) []prefixItem {
	type scored struct {
		item  prefixItem
		score int
	}
	var hits []scored
	seen := map[string]bool{}
	q := strings.TrimSpace(query)
	matcher := domain.CompileFilterMode(domain.ResolveFilterMode(nil, "fuzzy"), q)

	addItem := func(absPath, label, badge, detail, color string, isDir bool, boost int) {
		clean := domain.CleanFSPath(absPath)
		if clean == "" || seen[clean] {
			return
		}
		sc := boost
		if !matcher.IsEmpty() {
			ms, ok := matcher.MatchFields(label, filepath.Base(clean), clean)
			if !ok {
				return
			}
			sc += ms
		}
		seen[clean] = true
		hits = append(hits, scored{
			item: prefixItem{
				label:        label,
				insert:       clean,
				badge:        badge,
				detail:       detail,
				color:        color,
				asAttachment: true,
				isDir:        isDir,
			},
			score: sc,
		})
	}

	// 1. Direct path browsing when query starts with "/", "~/", "./", or "../"
	if strings.HasPrefix(q, "/") || strings.HasPrefix(q, "~/") || strings.HasPrefix(q, "./") || strings.HasPrefix(q, "../") {
		expanded := expandHomePrefix(q)
		dirPath := expanded
		baseFilter := ""
		if !strings.HasSuffix(expanded, string(filepath.Separator)) {
			dirPath = filepath.Dir(expanded)
			baseFilter = strings.ToLower(filepath.Base(expanded))
		}
		if entries, err := os.ReadDir(dirPath); err == nil {
			for _, ent := range entries {
				name := ent.Name()
				if strings.HasPrefix(name, ".") && !strings.HasPrefix(baseFilter, ".") {
					continue
				}
				if baseFilter != "" && !strings.Contains(strings.ToLower(name), baseFilter) {
					if _, ok := domain.FuzzySubseq(strings.ToLower(name), baseFilter); !ok {
						continue
					}
				}
				full := filepath.Join(dirPath, name)
				badge, col := "file", "cyan"
				lbl := name
				if ent.IsDir() {
					badge, col = "dir", "blue"
					lbl = name + "/"
				}
				seen[full] = true
				hits = append(hits, scored{
					item: prefixItem{
						label:        lbl,
						insert:       full,
						badge:        badge,
						detail:       full,
						color:        col,
						asAttachment: true,
						isDir:        ent.IsDir(),
					},
					score: 500,
				})
				if len(hits) >= 40 {
					break
				}
			}
		}
	}

	// 2. Recent captured attachments from Bright store (highest priority for @!)
	for _, att := range a.latestRecords("attachment", 40) {
		if att.BoolProp("archived") {
			continue
		}
		p := att.StringProp("path")
		if p == "" {
			continue
		}
		title := cmp.Or(att.StringProp("title"), att.StringProp("filename"), filepath.Base(p))
		addItem(p, title, "attach", cmp.Or(att.StringProp("mimeType"), p), "emerald", false, 300)
	}

	// 3. Tracked file & dir records in Bright store
	for _, f := range a.latestRecords("file", 80) {
		if f.BoolProp("archived") {
			continue
		}
		p := f.StringProp("path")
		if p != "" {
			addItem(p, cmp.Or(f.StringProp("basename"), filepath.Base(p)), "file", p, "cyan", false, 200)
		}
	}
	for _, d := range a.latestRecords("dir", 40) {
		if d.BoolProp("archived") {
			continue
		}
		p := d.StringProp("path")
		if p != "" {
			addItem(p, cmp.Or(d.StringProp("basename"), filepath.Base(p))+"/", "dir", p, "blue", true, 160)
		}
	}

	// 4. Live workspace files (bounded walk so zero frame lag)
	wsDirs := a.workspaceSearchDirs()
	if len(wsDirs) > 0 {
		root := wsDirs[0]
		scanned := 0
		const maxScan = 320
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if p == root {
				return nil
			}
			name := d.Name()
			if d.IsDir() {
				if strings.HasPrefix(name, ".") || name == "node_modules" || name == "vendor" || name == "dist" || name == "build" || name == "target" {
					return filepath.SkipDir
				}
			} else if strings.HasPrefix(name, ".") {
				return nil
			}
			rel, rerr := filepath.Rel(root, p)
			if rerr != nil {
				return nil
			}
			depth := strings.Count(rel, string(filepath.Separator))
			if depth > 4 {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			scanned++
			if scanned > maxScan {
				return fs.SkipAll
			}
			badge, col := "file", "cyan"
			lbl := rel
			if d.IsDir() {
				badge, col = "dir", "blue"
				lbl = rel + "/"
			}
			addItem(p, lbl, badge, p, col, d.IsDir(), 100-depth*10)
			return nil
		})
	}

	slices.SortStableFunc(hits, func(a, b scored) int {
		if a.score != b.score {
			return cmp.Compare(b.score, a.score)
		}
		return cmp.Compare(a.item.label, b.item.label)
	})
	limit := min(len(hits), 30)
	out := make([]prefixItem, limit)
	for i := 0; i < limit; i++ {
		out[i] = hits[i].item
	}
	return out
}

func expandHomePrefix(p string) string {
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			return filepath.Join(home, p[2:])
		}
	}
	if strings.HasPrefix(p, "./") || strings.HasPrefix(p, "../") {
		if wd, err := os.Getwd(); err == nil && wd != "" {
			return filepath.Join(wd, p)
		}
	}
	return p
}

func (a *App) commandPrefixCandidates(query string) []prefixItem {
	type scored struct {
		item  prefixItem
		score int
	}
	var hits []scored
	seen := map[string]bool{}
	matcher := domain.CompileFilterMode(domain.ResolveFilterMode(nil, "fuzzy"), strings.TrimSpace(query))

	add := func(label, insert, badge, detail, color string, boost int) {
		low := strings.ToLower(label)
		if seen[low] {
			return
		}
		sc := boost
		if !matcher.IsEmpty() {
			ms, ok := matcher.MatchFields(label, label, label+" "+detail)
			if !ok {
				return
			}
			sc += ms
		}
		seen[low] = true
		hits = append(hits, scored{
			item: prefixItem{
				label:  label,
				insert: insert,
				badge:  badge,
				detail: detail,
				color:  color,
			},
			score: sc,
		})
	}

	// 1. Saved `command` records from Bright store
	for _, rec := range a.latestRecords("command", 80) {
		if rec.BoolProp("archived") {
			continue
		}
		cmdText := strings.TrimSpace(rec.StringProp("command"))
		title := rec.Title()
		if cmdText == "" {
			cmdText = "/" + strings.ToLower(strings.ReplaceAll(title, " ", "-"))
		}
		boost := 250
		if a.isRecordStarred(rec) {
			boost = 350
		}
		add("/"+title, cmdText, "cmd", cmdText, "amber", boost)
	}

	// 2. Saved `prompt` records from Bright store
	for _, rec := range a.latestRecords("prompt", 80) {
		if rec.BoolProp("archived") {
			continue
		}
		body := cmp.Or(strings.TrimSpace(rec.StringProp("body")), strings.TrimSpace(rec.StringProp("prompt")), rec.Title())
		add("/"+rec.Title(), body, "prompt", truncateTitle(strings.Join(strings.Fields(body), " "), 52), "violet", 220)
	}

	// 3. Common AI CLI slash commands
	builtins := []struct{ name, desc string }{
		{"plan", "Create a step-by-step plan before making changes"},
		{"review", "Review current changes for bugs, risks, and style"},
		{"test", "Execute verification checks for current changes"},
		{"diff", "Inspect git diff and summarize changes"},
		{"fix", "Diagnose and fix the reported issue"},
		{"explain", "Explain how this code or subsystem works"},
		{"compact", "Summarize conversation context to save tokens"},
		{"status", "Show current workspace, git, and task status"},
		{"clear", "Start a fresh prompt context"},
		{"help", "Show available commands and shortcuts"},
	}
	for _, b := range builtins {
		add("/"+b.name, "/"+b.name, "slash", b.desc, "cyan", 120)
	}

	slices.SortStableFunc(hits, func(a, b scored) int {
		if a.score != b.score {
			return cmp.Compare(b.score, a.score)
		}
		return cmp.Compare(a.item.label, b.item.label)
	})
	limit := min(len(hits), 30)
	out := make([]prefixItem, limit)
	for i := 0; i < limit; i++ {
		out[i] = hits[i].item
	}
	return out
}

func (a *App) skillPrefixCandidates(query string) []prefixItem {
	type scored struct {
		item  prefixItem
		score int
	}
	var hits []scored
	seen := map[string]bool{}
	matcher := domain.CompileFilterMode(domain.ResolveFilterMode(nil, "fuzzy"), strings.TrimSpace(query))

	add := func(name, desc, source string, boost int) {
		low := strings.ToLower(name)
		if name == "" || seen[low] {
			return
		}
		sc := boost
		if !matcher.IsEmpty() {
			ms, ok := matcher.MatchFields(name, name, name+" "+desc)
			if !ok {
				return
			}
			sc += ms
		}
		seen[low] = true
		hits = append(hits, scored{
			item: prefixItem{
				label:  "$" + name,
				insert: "$" + name,
				badge:  cmp.Or(source, "skill"),
				detail: truncateTitle(desc, 58),
				color:  "violet",
			},
			score: sc,
		})
	}

	for _, sk := range domain.DiscoverSkills(a.workspaceSearchDirs()...) {
		boost := 200
		if sk.Source == "workspace" {
			boost = 300
		}
		add(sk.Name, sk.Description, sk.Source, boost)
	}
	for _, rec := range a.latestRecords("prompt", 60) {
		if rec.BoolProp("archived") {
			continue
		}
		if slices.Contains(rec.Tags(), "skill") {
			name := strings.ReplaceAll(strings.ToLower(rec.Title()), " ", "-")
			add(name, cmp.Or(rec.StringProp("description"), rec.Title()), "bright", 260)
		}
	}

	slices.SortStableFunc(hits, func(a, b scored) int {
		if a.score != b.score {
			return cmp.Compare(b.score, a.score)
		}
		return cmp.Compare(a.item.label, b.item.label)
	})
	limit := min(len(hits), 30)
	out := make([]prefixItem, limit)
	for i := 0; i < limit; i++ {
		out[i] = hits[i].item
	}
	return out
}

func (a *App) tagPrefixCandidates(query string) []prefixItem {
	type scored struct {
		item  prefixItem
		score int
	}
	var hits []scored
	seen := map[string]bool{}
	matcher := domain.CompileFilterMode(domain.ResolveFilterMode(nil, "fuzzy"), strings.TrimSpace(query))

	add := func(name, desc, color string, boost int) {
		norm := domain.NormalizeTagName(name)
		if norm == "" || seen[norm] {
			return
		}
		sc := boost
		if !matcher.IsEmpty() {
			ms, ok := matcher.MatchFields(norm, norm, norm+" "+desc)
			if !ok {
				return
			}
			sc += ms
		}
		seen[norm] = true
		hits = append(hits, scored{
			item: prefixItem{
				label:  "#" + norm,
				insert: "#" + norm,
				badge:  "tag",
				detail: cmp.Or(desc, "Bright tag"),
				color:  cmp.Or(color, "emerald"),
			},
			score: sc,
		})
	}

	for _, rec := range a.latestRecords("tag", 120) {
		if rec.BoolProp("archived") {
			continue
		}
		name := cmp.Or(rec.StringProp("name"), rec.Title())
		add(name, rec.StringProp("description"), rec.StringProp("color"), 250)
	}
	for _, tk := range a.latestRecords("task", 120) {
		for _, tg := range tk.Tags() {
			add(tg, "Used on tasks", "cyan", 120)
		}
	}

	slices.SortStableFunc(hits, func(a, b scored) int {
		if a.score != b.score {
			return cmp.Compare(b.score, a.score)
		}
		return cmp.Compare(a.item.label, b.item.label)
	})
	limit := min(len(hits), 30)
	out := make([]prefixItem, limit)
	for i := 0; i < limit; i++ {
		out[i] = hits[i].item
	}
	return out
}

// drawInputPrefixPopup paints the floating autocomplete popover above the active textbox
// or modal without stealing focus or violating exclusive Focus color rules.
func (a *App) drawInputPrefixPopup(sw, sh int, pal render.Palette) {
	if a.prefixes == nil {
		return
	}
	m, items, cur, ok := a.prefixes.snapshot()
	if !ok || sw < 32 || sh < 10 {
		return
	}
	maxVisible := min(8, len(items))
	boxW := min(sw-4, max(48, sw*55/100))
	boxH := maxVisible + 4
	x := max(2, (sw-boxW)/2)
	y := max(2, sh-boxH-2)
	if or := a.ui.currentOverlayRect(); a.ui.hasOverlay() && or.W > 0 {
		x = max(2, min(sw-boxW-2, or.X+2))
		if or.Y+or.H+boxH <= sh-1 {
			y = or.Y + or.H
		} else if or.Y-boxH >= 1 {
			y = or.Y - boxH
		} else {
			y = max(2, or.Y+or.H-boxH-1)
		}
	}

	box := render.Rect{X: x, Y: y, W: boxW, H: boxH}
	a.screen.DrawBox(box, pal.Border, pal.Surface, true)
	ix := box.X + 2
	iw := box.W - 4

	var title, badgeColor string
	switch m.Kind {
	case domain.PrefixPath:
		title, badgeColor = "@ PATHS & ATTACHMENTS", "cyan"
	case domain.PrefixCommand:
		title, badgeColor = "/ COMMANDS & PROMPTS", "amber"
	case domain.PrefixSkill:
		title, badgeColor = "$ SKILLS", "violet"
	case domain.PrefixTag:
		title, badgeColor = "# TAGS", "emerald"
	}
	hx := a.screen.DrawBadge(ix, box.Y+1, ix+iw, title, pal.Bg, pal.SemanticColor(badgeColor), true) + 1
	qLabel := string(m.Kind) + m.Query
	a.screen.DrawTruncated(hx, box.Y+1, max(4, ix+iw-hx-10), qLabel, pal.Text, pal.Surface, vt.AttrBold)
	cnt := fmt.Sprintf("%d/%d", cur+1, len(items))
	a.screen.DrawText(ix+iw-len(cnt), box.Y+1, len(cnt), cnt, pal.Muted, pal.Surface, 0)

	start := 0
	if cur >= maxVisible {
		start = cur - maxVisible + 1
	}
	if start+maxVisible > len(items) {
		start = max(0, len(items)-maxVisible)
	}
	for i := 0; i < maxVisible && start+i < len(items); i++ {
		idx := start + i
		it := items[idx]
		ry := box.Y + 2 + i
		bg := pal.Surface
		if idx == cur {
			bg = pal.FocusBg
			a.screen.FillRect(render.Rect{X: ix, Y: ry, W: iw, H: 1}, ' ', pal.Text, bg, 0)
			a.screen.SetCell(ix, ry, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}
		rx := ix + 2
		rw := iw - 2
		badgeW := min(10, max(6, len(it.badge)+2))
		lblW := min(max(18, rw*45/100), rw-badgeW-2)
		a.screen.DrawTruncated(rx, ry, lblW, it.label, pal.Text, bg, vt.AttrBold)
		bx := rx + lblW + 1
		a.screen.DrawTruncated(bx, ry, badgeW, it.badge, pal.SemanticColor(it.color), bg, vt.AttrBold)
		dx := bx + badgeW + 1
		if dx < ix+iw-2 && it.detail != "" {
			a.screen.DrawTruncated(dx, ry, ix+iw-dx, it.detail, pal.Muted, bg, 0)
		}
	}

	foot := "↑↓/ctrl+n/p move · tab/enter insert · esc dismiss"
	a.screen.DrawTruncated(ix, box.Y+box.H-2, iw, foot, pal.Muted, pal.Surface, 0)
}
