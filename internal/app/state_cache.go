package app

import (
	"context"
	"maps"
	"slices"
	"sort"
	"strings"

	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/mux"
	"bright/internal/render"
	"bright/internal/vt"
)

func sortBindings(rows []domain.Record) {
	sort.SliceStable(rows, func(i, j int) bool {
		mi, mj := strings.ToLower(rows[i].StringProp("mode")), strings.ToLower(rows[j].StringProp("mode"))
		if mi != mj {
			return mi < mj
		}
		ki, kj := strings.ToLower(rows[i].StringProp("key")), strings.ToLower(rows[j].StringProp("key"))
		if ki != kj {
			return ki < kj
		}
		return rows[i].ID < rows[j].ID
	})
}

func (a *App) activePomodoro() (domain.Record, bool) {
	for _, p := range a.ui.listOf("pomodoro") {
		st := p.StringProp("state")
		if st == "focus" || st == "break" || st == "paused" {
			return p, true
		}
	}
	if len(a.ui.listOf("pomodoro")) > 0 {
		return a.ui.listOf("pomodoro")[0], true
	}
	return domain.Record{}, false
}

func (a *App) openAgentQuestionCount() int {
	n := 0
	for _, kind := range []string{"decision", "question"} {
		for q := range a.cachedRecords(kind) {
			if domain.NeedsAnswer(q) {
				n++
			}
		}
	}
	return n
}

func (a *App) settingInt(id string, fallback int) int {
	for _, s := range a.ui.listOf(settingsKey) {
		if s.ID == id {
			if v, ok := s.Prop("value"); ok && v != nil {
				n := formFieldInt(v)
				if n > 0 || domain.FormatValue(v) == "0" {
					return n
				}
			}
		}
	}
	return fallback
}

func (a *App) settingBool(id string, fallback bool) bool {
	for _, s := range a.ui.listOf(settingsKey) {
		if s.ID == id {
			if v, ok := s.Prop("value"); ok && v != nil {
				return domain.Truthy(v)
			}
		}
	}
	return fallback
}

func (a *App) muxLeader() string {
	if v := strings.ToLower(strings.TrimSpace(a.ui.settingValue(domain.MuxLeaderSetting, domain.DefaultMuxLeader))); v != "" {
		return v
	}
	return domain.DefaultMuxLeader
}

func muxLeaderLiteralBytes(leader string) []byte {
	if k, err := keymap.ParseKey(leader); err == nil && len(k.Raw) > 0 {
		return k.Raw
	}
	return []byte{0x01}
}

// nounStyle resolves a noun's declarative icon, color, and color token name from its
// live NounSchema record so editing a noun's icon/color updates every surface at once.
func (a *App) nounStyle(kind string, pal render.Palette) (string, vt.Color, string) {
	for _, sc := range a.ui.cachedSchemas() {
		if sc.Kind == kind {
			icon := sc.Icon
			if icon == "" {
				icon = "◆"
			}
			colName := sc.Color
			if colName == "" {
				colName = "cyan"
			}
			return icon, pal.SemanticColor(colName), colName
		}
	}
	return "◆", pal.Cyan, "cyan"
}

func (a *App) defaultHarness() string {
	for _, s := range a.ui.listOf(settingsKey) {
		if s.ID == "agent.default_harness" {
			if v := strings.TrimSpace(s.StringProp("value")); v != "" {
				return v
			}
		}
	}
	return "claude"
}

func (a *App) activeProfile() domain.Record {
	if profID := a.composer.Profile(); profID != "" {
		for _, p := range a.ui.listOf("profile") {
			if p.ID == profID {
				return p
			}
		}
	}
	defH := a.defaultHarness()
	for _, p := range a.ui.listOf("profile") {
		if p.StringProp("harness") == defH {
			return p
		}
	}
	if len(a.ui.listOf("profile")) > 0 {
		return a.ui.listOf("profile")[0]
	}
	return domain.Record{
		ID:   defH + "-default",
		Kind: "profile",
		Props: map[string]any{
			"title":   strings.ToUpper(defH) + " · Default",
			"harness": defH,
			"model":   "default",
			"effort":  "high",
		},
	}
}

func (a *App) taskTitleByID(id string) string {
	if id == "" {
		return ""
	}
	for _, t := range a.ui.cachedTasks() {
		if t.ID == id {
			if title := t.StringProp("title"); title != "" {
				return title
			}
			return t.ID
		}
	}
	return id
}

func (a *App) taskBodyByID(id string) string {
	if id == "" {
		return ""
	}
	for _, t := range a.ui.cachedTasks() {
		if t.ID == id {
			if body := t.TaskBody(); body != "" {
				return body
			}
			return t.ID
		}
	}
	return id
}

func (a *App) savedPaneByID(id string) (domain.Record, bool) {
	if id == "" {
		return domain.Record{}, false
	}
	for _, p := range a.ui.listOf("pane") {
		if p.ID == id {
			return p, true
		}
	}
	if rec, ok := a.ui.loaded(domain.Ref{Kind: "pane", ID: id}); ok {
		return rec, true
	}
	return domain.Record{}, false
}

// enrichPaneInfo overlays user-edited store metadata (title, taskId) and linked
// task relations onto a live mux.PaneInfo snapshot so edits via `e` / `A` / `g r`
// immediately appear on Agents, Inspector, and Task Hub.
func (a *App) enrichPaneInfo(p mux.PaneInfo) mux.PaneInfo {
	if saved, ok := a.savedPaneByID(p.ID); ok {
		if title := strings.TrimSpace(saved.StringProp("title")); title != "" {
			p.Title = title
		}
		if _, hasTask := saved.Props["taskId"]; hasTask {
			p.TaskID = saved.StringProp("taskId")
		}
	}
	if p.TaskID == "" {
		if tids := a.linkedTaskIDs(domain.Ref{Kind: "pane", ID: p.ID}); len(tids) > 0 {
			p.TaskID = tids[0]
		}
	}
	return p
}

// pinnedInspectorRef is the record that the Inspector is pinned to, if it is pinned.
func (u *uiState) pinnedInspectorRef() (domain.Ref, bool) {
	ref := u.inspectorPinRef
	return ref, u.inspectorPinned && ref.Kind != "" && ref.ID != ""
}

// inspectorRecord resolves the record currently displayed in the right-hand
// Inspector drawer: either the pinned record (with live pane runtime overlay)
// or the currently focused record when live-following.
func (a *App) inspectorRecord() (domain.Record, bool, bool) {
	if pin, pinned := a.ui.pinnedInspectorRef(); pinned {
		if pin.Kind == "pane" && a.mux != nil {
			if p, ok := a.mux.Get(pin.ID); ok {
				return a.livePaneRecord(p), true, true
			}
		}
		if a.store != nil {
			if rec, err := a.store.Get(context.Background(), pin); err == nil {
				return rec, true, true
			}
		}
		if vrec, ok := a.virtualFSRecord(pin); ok {
			return vrec, true, true
		}
		return domain.Record{}, false, true
	}
	rec, ok := a.focusedRecord()
	return rec, ok, false
}

// livePaneRecord merges a live mux.PaneInfo with its stored pane record so
// Inspector, forms, Focus, and Feed see both user-edited props and live runtime state.
func (a *App) livePaneRecord(p mux.PaneInfo) domain.Record {
	p = a.enrichPaneInfo(p)
	live := paneToRecord(p)
	waiting := len(a.paneMessages(p.ID))
	if waiting > 0 {
		live.Props["waitingMessages"] = waiting
	}
	saved, ok := a.savedPaneByID(p.ID)
	if !ok {
		return live
	}
	merged := saved.Clone()
	if merged.Props == nil {
		merged.Props = map[string]any{}
	}
	for _, k := range []string{"runStatus", "alive", "cols", "rows"} {
		merged.Props[k] = live.Props[k]
	}
	if p.TermStatus != "" {
		merged.Props["termStatus"] = p.TermStatus
	}
	if waiting > 0 {
		merged.Props["waitingMessages"] = waiting
	}
	if strings.TrimSpace(merged.StringProp("title")) == "" {
		merged.Props["title"] = p.Title
	}
	if strings.TrimSpace(merged.StringProp("taskId")) == "" && p.TaskID != "" {
		merged.Props["taskId"] = p.TaskID
	}
	for _, k := range []string{"harness", "model", "command", "cwd"} {
		if strings.TrimSpace(merged.StringProp(k)) == "" && live.StringProp(k) != "" {
			merged.Props[k] = live.StringProp(k)
		}
	}
	if p.Status == "running" && !p.LastOutput.IsZero() && p.LastOutput.After(merged.UpdatedAt) {
		merged.UpdatedAt = p.LastOutput
	}
	return merged
}

func (a *App) paneTitleByID(id string) string {
	if id == "" {
		return ""
	}
	if saved, ok := a.savedPaneByID(id); ok {
		if title := strings.TrimSpace(saved.StringProp("title")); title != "" {
			return title
		}
	}
	if a.mux != nil {
		if p, ok := a.mux.Get(id); ok && strings.TrimSpace(p.Title) != "" {
			return p.Title
		}
	}
	return id
}

// isPaneAliveForFeed reports whether paneID currently has a living (non-exited) process.
func (a *App) isPaneAliveForFeed(paneID string) bool {
	return paneID == "" || slices.Contains(a.alivePanes(), paneID)
}

// alivePanes are the panes with a living process, sorted. The list of the multiplexer has
// every pane that runs, and the daemon's client keeps it in memory, so this never asks the
// daemon. Mux.Get would, for each pane that is not in the list.
func (a *App) alivePanes() []string {
	if a.mux == nil {
		return a.ui.savedAlivePanes()
	}
	var out []string
	for _, p := range a.mux.List() {
		if p.Alive && p.Status != "exited" {
			out = append(out, p.ID)
		}
	}
	slices.Sort(out)
	return out
}

// savedAlivePanes are the panes that ran when they were saved, for an app without panes of
// its own. A page's list of panes says more than the other loaded records.
func (u *uiState) savedAlivePanes() []string {
	alive := map[string]bool{}
	for _, list := range [][]domain.Record{u.recordsOf("pane"), u.listOf("pane")} {
		for _, p := range list {
			on, known := p.Props["alive"].(bool)
			st := p.StringProp("runStatus")
			alive[p.ID] = (on || !known) && st != "" && st != "exited"
		}
	}
	maps.DeleteFunc(alive, func(_ string, on bool) bool { return !on })
	return slices.Sorted(maps.Keys(alive))
}

func (a *App) linkedTaskIDs(ref domain.Ref) []string { return a.taskIndex.of(ref) }

func (a *App) artifactsForPaneOrTask(paneID, taskID string) []domain.Record {
	var out []domain.Record
	match := func(r domain.Record) bool {
		if paneID != "" && r.StringProp("paneId") == paneID {
			return true
		}
		if taskID != "" && (r.StringProp("taskId") == taskID || slices.Contains(a.linkedTaskIDs(r.Ref()), taskID)) {
			return true
		}
		return false
	}
	for _, kind := range []string{"decision", "question"} {
		for q := range a.cachedRecords(kind) {
			if match(q) {
				out = append(out, q)
			}
		}
	}
	for _, pr := range a.ui.cachedPulls() {
		if match(pr) {
			out = append(out, pr)
		}
	}
	showCodeFiles := a.settingBool(domain.CodeFileInArtifactsSetting, false)
	for _, d := range a.ui.listOf("document") {
		if !showCodeFiles && domain.ShouldFileAsCodeFile(d) {
			continue
		}
		if match(d) {
			out = append(out, d)
		}
	}
	if showCodeFiles {
		for cf := range a.cachedRecords(domain.CodeFileKind) {
			if match(cf) {
				out = append(out, cf)
			}
		}
	}
	for _, cx := range a.ui.cachedContexts() {
		if match(cx) {
			out = append(out, cx)
		}
	}
	for _, l := range a.ui.listOf("link") {
		if match(l) {
			out = append(out, l)
		}
	}
	for _, sn := range a.ui.listOf("snippet") {
		if match(sn) {
			out = append(out, sn)
		}
	}
	for sv := range a.cachedRecords("service") {
		if match(sv) {
			out = append(out, sv)
		}
	}
	for _, v := range a.ui.listOf("video") {
		if match(v) {
			out = append(out, v)
		}
	}
	sortPinnedStarredFirst(out)
	return out
}

func paneToRecord(p mux.PaneInfo) domain.Record {
	props := map[string]any{
		"title":     p.Title,
		"harness":   p.Harness,
		"model":     p.Model,
		"runStatus": p.Status,
		"alive":     p.Alive,
		"cols":      p.Cols,
		"rows":      p.Rows,
		"command":   p.Command,
		"cwd":       p.Cwd,
		"taskId":    p.TaskID,
	}
	if p.TermStatus != "" {
		props["termStatus"] = p.TermStatus
	}
	return domain.Record{
		ID:        p.ID,
		Kind:      "pane",
		CreatedAt: p.StartedAt,
		UpdatedAt: p.LastOutput,
		Props:     props,
	}
}

func orderTaskTree(tasks []domain.Record) []domain.Record {
	children := map[string][]domain.Record{}
	var roots []domain.Record
	byID := map[string]domain.Record{}
	for _, t := range tasks {
		byID[t.ID] = t
	}
	for _, t := range tasks {
		pid := t.StringProp("parentId")
		if pid != "" {
			if _, ok := byID[pid]; ok {
				children[pid] = append(children[pid], t)
				continue
			}
		}
		roots = append(roots, t)
	}
	lessTask := func(a, b domain.Record) bool {
		oa, ob := a.IntProp("order"), b.IntProp("order")
		if oa != ob {
			if oa == 0 {
				return false
			}
			if ob == 0 {
				return true
			}
			return oa < ob
		}
		return a.CreatedAt.Before(b.CreatedAt)
	}
	sort.SliceStable(roots, func(i, j int) bool { return lessTask(roots[i], roots[j]) })
	var out []domain.Record
	var walk func(rec domain.Record)
	walk = func(rec domain.Record) {
		out = append(out, rec)
		kids := children[rec.ID]
		sort.SliceStable(kids, func(i, j int) bool { return lessTask(kids[i], kids[j]) })
		for _, k := range kids {
			walk(k)
		}
	}
	for _, r := range roots {
		walk(r)
	}
	return out
}
