package app

import (
	"cmp"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/promptbank"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// prefixItem is one completion candidate shown in the floating sigil popup.
type prefixItem struct {
	label        string
	insert       string
	badge        string
	detail       string
	color        string
	asAttachment bool
	next         string // tab writes this and the popup stays open, for a folder or a noun
	picksRef     bool   // opens the picker for references
	runAction    func() // inline editor slash command trigger
}

type scoredPrefix struct {
	item  prefixItem
	score int
}

func topPrefixItems(hits []scoredPrefix, limit int) []prefixItem {
	slices.SortStableFunc(hits, func(a, b scoredPrefix) int {
		return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(a.item.label, b.item.label))
	})
	n := min(len(hits), limit)
	out := make([]prefixItem, n)
	for i := range n {
		out[i] = hits[i].item
	}
	return out
}

// inputPrefixState holds strictly encapsulated state for the popup of the sigils @ / $ #
// in all Mabuchii textboxes. Zero exported fields.
type inputPrefixState struct {
	active         bool
	dismissedToken string
	match          domain.InputPrefixMatch
	items          []prefixItem
	idx            int
}

func newInputPrefixState() *inputPrefixState { return &inputPrefixState{} }
func (s *inputPrefixState) isActive() bool   { return s != nil && s.active && len(s.items) > 0 }
func (s *inputPrefixState) clearDismissed() {
	if s != nil {
		s.dismissedToken = ""
	}
}
func (s *inputPrefixState) isDismissed(m domain.InputPrefixMatch) bool {
	return s != nil && s.dismissedToken == prefixTokenKey(m)
}
func (s *inputPrefixState) currentMatch() domain.InputPrefixMatch {
	if s == nil {
		return domain.InputPrefixMatch{}
	}
	return s.match
}
func (s *inputPrefixState) close() {
	if s != nil {
		s.active, s.items, s.idx = false, nil, 0
	}
}
func (s *inputPrefixState) dismiss() {
	if s != nil {
		s.dismissedToken = prefixTokenKey(s.match)
		s.close()
	}
}
func (s *inputPrefixState) move(delta int) {
	if s != nil && len(s.items) > 0 {
		n := len(s.items)
		s.idx = ((s.idx+delta)%n + n) % n
	}
}
func (s *inputPrefixState) selected() (prefixItem, bool) {
	if !s.isActive() {
		return prefixItem{}, false
	}
	return s.items[clampIdx(s.idx, len(s.items))], true
}
func (s *inputPrefixState) snapshot() (domain.InputPrefixMatch, []prefixItem, int, bool) {
	if !s.isActive() {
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
	if m != s.match {
		prevLabel = string(m.Kind) + m.Query // typed in full, so it is meant
	}
	if !slices.ContainsFunc(items, func(it prefixItem) bool { return it.label == prevLabel }) && s.active && len(s.items) > 0 {
		prevLabel = s.items[clampIdx(s.idx, len(s.items))].label
	}
	s.active, s.match, s.items, s.idx = true, m, items, 0
	if i := slices.IndexFunc(items, func(it prefixItem) bool { return prevLabel != "" && it.label == prevLabel }); i >= 0 {
		s.idx = i
	}
}

func prefixTokenKey(m domain.InputPrefixMatch) string {
	return fmt.Sprintf("%s:%d:%s", m.Kind, m.StartRune, m.Query)
}
func (u *uiState) inputPrefixesEnabled() bool { return u.settingBool("ui.input_prefixes", true) }
func (a *App) closeInputPrefixPopup()         { a.prefixes.close() }

func (a *App) handlePrefixPopupWheel(delta int) bool {
	if a.prefixes == nil || !a.prefixes.isActive() {
		return false
	}
	a.prefixes.move(delta)
	return true
}

// syncInputPrefixPopup inspects the active insert-mode textbox and opens, updates, or
// closes the universal @ / $ # autocomplete popup.
func (a *App) syncInputPrefixPopup() {
	if a.prefixes == nil {
		a.prefixes = newInputPrefixState()
	}
	if !a.ui.inputPrefixesEnabled() {
		a.prefixes.close()
		return
	}
	tgt, ok := a.activeTextTarget(false)
	if !ok || !tgt.isInsert() {
		a.prefixes.close()
		return
	}
	if tgt.label() == "dashboard" && a.dashboardCodedFormActive() {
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
	a.prefixes.openWith(m, a.prefixCandidates(tgt, m))
}

// handleInputPrefixKey intercepts navigation, acceptance, and dismissal keys while the
// floating prefix autocomplete popup is visible.
func (a *App) handleInputPrefixKey(k keymap.Key) bool {
	if !a.prefixes.isActive() {
		return false
	}
	tgt, ok := a.activeTextTarget(false)
	if !ok || !tgt.isInsert() {
		a.prefixes.close()
		return false
	}
	switch k.Name {
	case "down", "ctrl+n":
		a.prefixes.move(1)
	case "up", "ctrl+p":
		a.prefixes.move(-1)
	case "esc":
		a.prefixes.dismiss()
	case "tab", "ctrl+i":
		a.acceptInputPrefixItem(tgt, true)
	case "enter", "ctrl+m":
		if a.ui.isPasting() {
			a.prefixes.close()
			return false
		}
		a.acceptInputPrefixItem(tgt, false)
	default:
		return false
	}
	return true
}

// acceptInputPrefixItem puts the selected item in place of the token. drillDir goes on into a
// folder instead.
func (a *App) acceptInputPrefixItem(tgt textTarget, drillDir bool) {
	item, ok := a.prefixes.selected()
	if !ok {
		a.prefixes.close()
		return
	}
	m := a.prefixes.currentMatch()
	if item.runAction != nil {
		a.prefixes.close()
		a.prefixes.clearDismissed()
		tgt.replaceToken(m.TokenLen, "", false)
		item.runAction()
		return
	}
	if item.picksRef {
		a.prefixes.close()
		a.openRefPicker(m.TokenLen, "")
		return
	}
	if item.next != "" && (drillDir || item.insert == "") {
		tgt.replaceToken(m.TokenLen, item.next, false)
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
	a.ui.setStatus(fmt.Sprintf("Inserted %s (%s)", item.label, item.badge), false)
}

func (a *App) prefixCandidates(tgt textTarget, m domain.InputPrefixMatch) []prefixItem {
	switch m.Kind {
	case domain.PrefixPath:
		return a.pathPrefixCandidates(m.Query)
	case domain.PrefixCommand:
		if query, ok := strings.CutPrefix("/"+m.Query, domain.RefTokenPrefix); ok {
			return a.refPrefixCandidates(query)
		}
		if nounQ, isNew := cutNewPrefixQuery(m.Query); isNew {
			return a.omniNewNounCandidates("/", nounQ)
		}
		base := withRefPicker(m.Query, a.lib.commandPrefixCandidates(m.Query))
		inline := a.inlineSlashCandidates(tgt.label(), m.Query)
		if tgt.label() == "dashboard" {
			omni := a.omniSlashCandidates(m.Query)
			if omni == nil && strings.TrimSpace(m.Query) != "" {
				return nil // exact slash command completed: Enter executes immediately
			}
			inline = append(omni, inline...)
		}
		if len(inline) == 0 {
			return base
		}
		seen := make(map[string]bool, len(inline))
		for _, it := range inline {
			seen[strings.ToLower(it.label)] = true
		}
		out := append(make([]prefixItem, 0, len(inline)+len(base)), inline...)
		for _, it := range base {
			if !seen[strings.ToLower(it.label)] {
				out = append(out, it)
			}
		}
		return out
	case domain.PrefixSkill:
		return a.skillPrefixCandidates(m.Query)
	case domain.PrefixTag:
		if reQ, isRe := domain.CutReplyPrefixQuery(m.Query); isRe {
			return a.omniReplyPaneCandidates(reQ)
		}
		if nounQ, isNew := cutNewPrefixQuery(m.Query); isNew {
			return a.omniNewNounCandidates("#", nounQ)
		}
		items := a.lib.tagPrefixCandidates(m.Query)
		q := strings.ToLower(strings.TrimSpace(m.Query))
		reItem := prefixItem{
			label:  domain.ReplyTagPrefix,
			next:   domain.ReplyTagPrefix,
			badge:  "reply",
			detail: "Reply directly to an agent pane (most recently replied first)",
			color:  "cyan",
		}
		newItem := prefixItem{
			label:  "#new",
			next:   "#new ",
			badge:  "create",
			detail: "Create any noun record (#new <noun>)",
			color:  "cyan",
		}
		if q != "" && strings.HasPrefix("re:", q) {
			items = append([]prefixItem{reItem}, items...)
		} else if q == "" {
			items = append(items, reItem)
		}
		if q != "" && strings.HasPrefix("new", q) {
			items = append([]prefixItem{newItem}, items...)
		} else if q == "" {
			items = append(items, newItem)
		}
		return items
	default:
		return nil
	}
}

func (a *App) inlineSlashCandidates(targetName, query string) []prefixItem {
	type cmdSpec struct {
		cmd, alias, badge, detail, color string
		run                              func()
	}
	var specs []cmdSpec
	switch targetName {
	case "checklists", "checklist_modal":
		isModal := targetName == "checklist_modal"
		send := func(in page.Intent) {
			if isModal {
				a.tellModal(overlayChecklist, in)
			} else {
				a.tell(pageChecklists, in)
			}
		}
		commit := func(keep bool) {
			f, _ := a.factsOf(pageChecklists)
			if isModal {
				f, _ = a.modalFacts(overlayChecklist)
			}
			switch {
			case f.Extra["listEditing"] == "true":
				send(page.Command{Name: "commit_list"})
			case f.Extra["statesEditing"] == "true":
				send(page.Command{Name: "commit_states"})
			case keep:
				send(page.Command{Name: "commit_item", Arg: "keep"})
			default:
				send(page.Command{Name: "commit_item"})
			}
		}
		specs = []cmdSpec{
			{"/status", "/state", "state", "Pick item state (/state)", "emerald", func() { commit(true); send(page.Command{Name: "pick_state"}) }},
			{"/states", "", "states", "Edit checklist custom states", "cyan", func() { commit(false); send(page.Command{Name: "edit_states"}) }},
			{"/title", "/rename", "title", "Rename checklist title (/rename)", "amber", func() { commit(false); send(page.Command{Name: "rename_list", Arg: "A"}) }},
			{"/fields", "/edit", "fields", "Edit all record fields (/edit)", "violet", func() { commit(true); a.executeBoundAction("record.set", nil) }},
			{"/tags", "", "tags", "Set tags on focused item", "emerald", func() { commit(true); a.executeBoundAction("tag.set", nil) }},
			{"/project", "", "project", "Assign to project", "blue", func() { commit(true); a.executeBoundAction("project.assign", nil) }},
		}
	case "tasks", "tasks_modal":
		if targetName == "tasks" && !a.tasksEditing() {
			return nil
		}
		commit := func(act string) func() {
			return func() {
				if targetName == "tasks_modal" {
					a.tellModal(overlayTasks, page.Command{Name: "commit", Arg: "keep"})
				} else {
					a.tell(pageTasks, page.Command{Name: "commit", Arg: "keep"})
				}
				a.executeBoundAction(act, nil)
			}
		}
		statusAct := "task.pick_status"
		if rec, ok := a.focusedRecord(); ok && rec.Kind == "checklist_item" {
			statusAct = "checklist_item.pick_state"
		}
		specs = []cmdSpec{
			{"/status", "/state", "status", "Pick item status", "emerald", commit(statusAct)},
			{"/priority", "", "priority", "Pick task priority", "amber", commit("task.pick_priority")},
			{"/today", "", "today", "Toggle task for Today", "cyan", commit("task.mark_today")},
			{"/tags", "", "tags", "Set tags on task", "emerald", commit("tag.set")},
			{"/project", "", "project", "Assign task to project", "blue", commit("project.assign")},
			{"/fields", "/edit", "fields", "Edit all record fields (/edit)", "violet", commit("record.set")},
		}
	default:
		return nil
	}
	q := strings.ToLower(strings.TrimSpace(query))
	matcher := domain.CompileFilterMode(domain.ResolveFilterMode(nil, "fuzzy"), q)
	var out []prefixItem
	for _, sp := range specs {
		lbl := sp.cmd
		if q != "" {
			if _, ok := matcher.MatchFields(sp.cmd, sp.alias, sp.cmd+" "+sp.alias+" "+sp.detail); !ok {
				continue
			}
			if sp.alias != "" && strings.HasPrefix(sp.alias, "/"+q) && !strings.HasPrefix(sp.cmd, "/"+q) {
				lbl = sp.alias
			}
		}
		out = append(out, prefixItem{label: lbl, badge: sp.badge, detail: sp.detail, color: sp.color, runAction: sp.run})
	}
	return out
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
	if pid := a.ui.activeProjectID(); pid != "" && a.store != nil {
		if proj, err := a.stored(a.ctxBG(), domain.Ref{Kind: "project", ID: pid}); err == nil {
			add(proj.StringProp("dir"))
			add(proj.StringProp("path"))
			add(proj.StringProp("cwd"))
		}
		for _, d := range a.lib.latestRecords("dir", 60) {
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
	var hits []scoredPrefix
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
		next := ""
		if isDir {
			next = "@" + strings.TrimRight(clean, "/") + "/"
		}
		hits = append(hits, scoredPrefix{item: prefixItem{label: label, insert: clean, badge: badge, detail: detail, color: color, asAttachment: true, next: next}, score: sc})
	}

	// 1. A query with a slash names a folder: show what is in it.
	if items := a.folderCandidates(q); len(items) > 0 {
		return items
	}

	// 2. Recent captured attachments, files, and dirs from Mabuchii store
	for _, att := range a.lib.latestRecords("attachment", 40) {
		if p := att.StringProp("path"); !att.BoolProp("archived") && p != "" {
			addItem(p, cmp.Or(att.StringProp("title"), att.StringProp("filename"), filepath.Base(p)), "attach", cmp.Or(att.StringProp("mimeType"), p), "emerald", false, 300)
		}
	}
	for _, f := range a.lib.latestRecords("file", 80) {
		if p := f.StringProp("path"); !f.BoolProp("archived") && p != "" {
			addItem(p, cmp.Or(f.StringProp("basename"), filepath.Base(p)), "file", p, "cyan", false, 200)
		}
	}
	for _, d := range a.lib.latestRecords("dir", 40) {
		if p := d.StringProp("path"); !d.BoolProp("archived") && p != "" {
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

	return topPrefixItems(hits, 30)
}

// maxFolderItems is how many entries of a folder the popup lists.
const maxFolderItems = 200

// folderCandidates lists the folder that a query names up to its last slash, filtered by what
// comes after it. It is empty when there is no such folder.
func (a *App) folderCandidates(query string) []prefixItem {
	slash := strings.LastIndexByte(query, '/')
	if slash < 0 {
		return nil
	}
	typed, filter := query[:slash+1], strings.ToLower(query[slash+1:])
	folder, entries := a.readTypedFolder(typed)
	var starts, others []prefixItem
	for _, ent := range entries {
		name := ent.Name()
		low := strings.ToLower(name)
		if strings.HasPrefix(name, ".") && !strings.HasPrefix(filter, ".") {
			continue
		}
		into := &starts
		if !strings.HasPrefix(low, filter) {
			if _, ok := domain.FuzzySubseq(low, filter); !ok {
				continue
			}
			into = &others
		}
		full := filepath.Join(folder, name)
		item := prefixItem{label: name, insert: full, badge: "file", detail: domain.ShortCwd(full), color: "cyan", asAttachment: true}
		if isFolder(full, ent) {
			item.label, item.badge, item.color = name+"/", "dir", "blue"
			item.next = "@" + typed + name + "/"
		}
		*into = append(*into, item)
	}
	items := append(starts, others...)
	return items[:min(len(items), maxFolderItems)]
}

// readTypedFolder reads a folder as it was typed: from the root, from ~, or inside one of the
// folders of the workspace.
func (a *App) readTypedFolder(typed string) (string, []os.DirEntry) {
	var places []string
	if rest, home := strings.CutPrefix(typed, "~/"); home {
		dir, err := os.UserHomeDir()
		if err != nil {
			return "", nil
		}
		places = []string{filepath.Join(dir, rest)}
	} else if filepath.IsAbs(typed) {
		places = []string{filepath.Clean(typed)}
	} else {
		for _, dir := range a.workspaceSearchDirs() {
			places = append(places, filepath.Join(dir, typed))
		}
	}
	for _, place := range places {
		if entries, err := os.ReadDir(place); err == nil {
			return place, entries
		}
	}
	return "", nil
}

// isFolder follows links.
func isFolder(path string, ent os.DirEntry) bool {
	if ent.Type()&fs.ModeSymlink == 0 {
		return ent.IsDir()
	}
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func (l *library) commandPrefixCandidates(query string) []prefixItem {
	var hits []scoredPrefix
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
		hits = append(hits, scoredPrefix{item: prefixItem{label: label, insert: insert, badge: badge, detail: detail, color: color}, score: sc})
	}

	// 1. Saved `command` records from Mabuchii store
	for _, rec := range l.latestRecords("command", 80) {
		if rec.BoolProp("archived") {
			continue
		}
		cmdText := strings.TrimSpace(rec.StringProp("command"))
		title := rec.Title()
		if cmdText == "" {
			cmdText = "/" + strings.ToLower(strings.ReplaceAll(title, " ", "-"))
		}
		boost := 250
		if l.ui.isRecordStarred(rec) {
			boost = 350
		}
		add("/"+title, cmdText, "cmd", cmdText, "amber", boost)
	}

	// 2. Saved `prompt` & `dictation` records from Mabuchii store
	for _, rec := range promptbank.MergeRecords(l.latestRecords("prompt", 80), l.latestRecords(domain.DictationKind, 60)) {
		body, badge, col := domain.PromptText(rec), "prompt", "violet"
		if domain.IsDictationPrompt(rec) {
			badge, col = "🎙 dict", "emerald"
		}
		add("/"+rec.Title(), body, badge, truncateTitle(strings.Join(strings.Fields(body), " "), 52), col, 220)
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

	return topPrefixItems(hits, 30)
}

func (a *App) skillPrefixCandidates(query string) []prefixItem {
	var hits []scoredPrefix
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
		hits = append(hits, scoredPrefix{item: prefixItem{label: "$" + name, insert: "$" + name, badge: cmp.Or(source, "skill"), detail: truncateTitle(desc, 58), color: "violet"}, score: sc})
	}

	for _, sk := range domain.DiscoverSkills(a.workspaceSearchDirs()...) {
		boost := 200
		if sk.Source == "workspace" {
			boost = 300
		}
		add(sk.Name, sk.Description, sk.Source, boost)
	}
	for _, rec := range a.lib.latestRecords("prompt", 60) {
		if rec.BoolProp("archived") {
			continue
		}
		if slices.Contains(rec.Tags(), "skill") {
			name := strings.ReplaceAll(strings.ToLower(rec.Title()), " ", "-")
			add(name, cmp.Or(rec.StringProp("description"), rec.Title()), "mabuchii", 260)
		}
	}

	return topPrefixItems(hits, 30)
}

func (l *library) tagPrefixCandidates(query string) []prefixItem {
	var hits []scoredPrefix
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
		hits = append(hits, scoredPrefix{item: prefixItem{label: "#" + norm, insert: "#" + norm, badge: "tag", detail: cmp.Or(desc, "Mabuchii tag"), color: cmp.Or(color, "emerald")}, score: sc})
	}

	for _, rec := range l.latestRecords("tag", 120) {
		if rec.BoolProp("archived") {
			continue
		}
		name := cmp.Or(rec.StringProp("name"), rec.Title())
		tp := rec.TagProgram()
		boost := 250
		if tp.Makes() != "" || tp.Profile() != "" || tp.SpawnsPane() {
			boost += 60
		}
		add(name, rec.StringProp("description"), rec.StringProp("color"), boost)
	}
	for _, tk := range l.latestRecords("task", 120) {
		for _, tg := range tk.Tags() {
			add(tg, "Used on tasks", "cyan", 120)
		}
	}

	if q := strings.TrimSpace(query); q != "" {
		lowQ := strings.ToLower(domain.NormalizeTagName(q))
		exact := false
		hasLongerName := false
		for _, h := range hits {
			name := strings.ToLower(strings.TrimPrefix(h.item.label, "#"))
			if name == lowQ {
				exact = true
			} else if strings.HasPrefix(name, lowQ) {
				hasLongerName = true
			}
		}
		if exact && !hasLongerName {
			return nil
		}
	}
	return topPrefixItems(hits, 30)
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
	box := a.inputPrefixPopupRect(sw, sh, len(items))
	maxVisible := min(len(items), max(1, box.H-4))
	a.screen.DrawBox(box, pal.Border, pal.Surface, true)
	ix := box.X + 2
	iw := box.W - 4

	var title, badgeColor string
	switch m.Kind {
	case domain.PrefixPath:
		title, badgeColor = "@ PATHS & ATTACHMENTS", "cyan"
	case domain.PrefixCommand:
		title, badgeColor = "/ COMMANDS & PROMPTS", "amber"
		if strings.HasPrefix("/"+m.Query, domain.RefTokenPrefix) {
			title = "/ref REFERENCES"
		}
	case domain.PrefixSkill:
		title, badgeColor = "$ SKILLS", "violet"
	case domain.PrefixTag:
		title, badgeColor = "# TAGS", "emerald"
		if _, isRe := domain.CutReplyPrefixQuery(m.Query); isRe {
			title, badgeColor = "#re: REPLY TO AGENT", "cyan"
		}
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

	foot := page.JoinHints(
		page.Hint("move", "↑↓", defaultNextItemKey, "p"),
		page.Hint("insert", "enter"),
		page.Hint("insert or open", "tab"),
		page.Hint("dismiss", "esc"),
	)
	a.screen.DrawTruncated(ix, box.Y+box.H-2, iw, foot, pal.Muted, pal.Surface, 0)
}
