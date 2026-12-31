package app

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"sort"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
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

func (u *uiState) activePomodoro() (domain.Record, bool) {
	for _, p := range u.listOf("pomodoro") {
		st := p.StringProp("state")
		if st == "focus" || st == "break" || st == "paused" {
			return p, true
		}
	}
	if len(u.listOf("pomodoro")) > 0 {
		return u.listOf("pomodoro")[0], true
	}
	return domain.Record{}, false
}

func (l *library) openAgentQuestionCount() int {
	n := 0
	for _, kind := range []string{"decision", "question"} {
		for q := range l.cachedRecords(kind) {
			if domain.NeedsAnswer(q) {
				n++
			}
		}
	}
	return n
}

func (u *uiState) settingInt(id string, fallback int) int {
	if s, ok := u.setting(id); ok {
		if v, ok := s.Prop("value"); ok && v != nil {
			if n := formFieldInt(v); n > 0 || domain.FormatValue(v) == "0" {
				return n
			}
		}
	}
	return fallback
}

func (u *uiState) settingBool(id string, fallback bool) bool {
	if s, ok := u.setting(id); ok {
		if v, ok := s.Prop("value"); ok && v != nil {
			return domain.Truthy(v)
		}
	}
	return fallback
}

func (u *uiState) muxLeader() string {
	if v := strings.ToLower(strings.TrimSpace(u.settingValue(domain.MuxLeaderSetting, domain.DefaultMuxLeader))); v != "" {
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
func (u *uiState) nounStyle(kind string, pal render.Palette) (string, vt.Color, string) {
	sc := u.schemaFor(kind)
	icon := cmp.Or(sc.Icon, "◆")
	colName := cmp.Or(sc.Color, "cyan")
	return icon, pal.SemanticColor(colName), colName
}

func (a *App) nounStyle(kind string, pal render.Palette) (string, vt.Color, string) {
	return a.ui.nounStyle(kind, pal)
}

func (u *uiState) defaultHarness() string {
	return u.settingString("agent.default_harness", "claude")
}

func (a *App) activeProfile() domain.Record {
	if profID := a.composer.Profile(); profID != "" {
		for _, p := range a.ui.listOf("profile") {
			if p.ID == profID {
				return p
			}
		}
	}
	defH := a.ui.defaultHarness()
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

func (u *uiState) taskTitleByID(id string) string {
	if id == "" {
		return ""
	}
	for _, t := range u.cachedTasks() {
		if t.ID == id {
			if title := t.StringProp("title"); title != "" {
				return title
			}
			return t.ID
		}
	}
	return id
}

func (u *uiState) savedPaneByID(id string) (domain.Record, bool) {
	if id == "" {
		return domain.Record{}, false
	}
	if rec, ok := u.loaded(domain.Ref{Kind: "pane", ID: id}); ok {
		return rec, true
	}
	for _, p := range u.listOf("pane") {
		if p.ID == id {
			return p, true
		}
	}
	return domain.Record{}, false
}

// enrichPaneInfo overlays user-edited store metadata (title, taskId) and linked
// task relations onto a live mux.PaneInfo snapshot so edits via `e` / `A` / `g r`
// immediately appear on Agents, Inspector, and Task Hub.
func (l *library) enrichPaneInfo(p mux.PaneInfo) mux.PaneInfo {
	if saved, ok := l.ui.savedPaneByID(p.ID); ok {
		if title := strings.TrimSpace(saved.StringProp("title")); title != "" {
			p.Title = title
		}
		if _, hasTask := saved.Props["taskId"]; hasTask {
			p.TaskID = saved.StringProp("taskId")
		}
	}
	if p.TaskID == "" {
		if tids := l.linkedTaskIDs(domain.Ref{Kind: "pane", ID: p.ID}); len(tids) > 0 {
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
		if pin.Kind == "pane" {
			if p, ok := a.livePane(pin.ID); ok {
				return a.mail.livePaneRecord(p), true, true
			}
		}
		if a.reads != nil {
			if rec, ok := a.reads.record(pin); ok {
				return rec, true, true
			}
		}
		if vrec, ok := a.virtualFSRecord(pin); ok {
			return vrec, true, true
		}
		return domain.Record{}, false, true
	}
	rec, ok := a.focusedRecord()
	if ok && rec.Kind == "pane" {
		if p, live := a.livePane(rec.ID); live {
			rec = a.mail.livePaneRecord(p)
		}
	}
	return rec, ok, false
}

// syntheticRecordKind reports whether rec is an in-memory ephemeral record that has not yet
// been persisted in the store: "live" for an unpersisted live mux pane, "virtual" for an
// untracked filesystem file/dir, or "" when backed by a persisted store record.
// Reads only in-memory caches so it is safe to call during frame rendering.
func (a *App) syntheticRecordKind(rec domain.Record) string {
	ref := rec.Ref()
	if ref.IsZero() {
		return ""
	}
	switch ref.Kind {
	case "pane":
		if _, saved := a.ui.savedPaneByID(ref.ID); saved {
			return ""
		}
		if a.reads != nil {
			if _, stored := a.reads.record(ref); stored {
				return ""
			}
		}
		if _, live := a.livePane(ref.ID); live {
			return "live"
		}
	case "file", "dir":
		if a.reads != nil {
			if _, stored := a.reads.record(ref); stored {
				return ""
			}
		}
		return "virtual"
	}
	return ""
}

// ensurePersistedPaneRecord materializes an unpersisted live pane into the store before a
// mutating action (edit, star, tag, relate, project/task assign) so edits never fail with
// a raw "record not found" error.
func (a *App) ensurePersistedPaneRecord(rec domain.Record) domain.Record {
	if rec.Kind != "pane" || rec.ID == "" || a.store == nil {
		return rec
	}
	ctx := domain.WithBackgroundOrigin(context.Background(), "Mabuchii")
	if existing, err := a.stored(ctx, rec.Ref()); err == nil {
		return existing
	}
	props := maps.Clone(rec.Props)
	if props == nil {
		props = map[string]any{}
	}
	if p, ok := a.livePane(rec.ID); ok {
		for k, v := range a.mail.livePaneRecord(p).Props {
			if _, exists := props[k]; !exists {
				props[k] = v
			}
		}
	}
	if len(props) == 0 {
		return rec
	}
	created, err := a.store.Upsert(ctx, "pane", rec.ID, props)
	if err != nil {
		return rec
	}
	a.reloadCache()
	return created
}

// ensurePersistedRecord materializes a synthetic record (virtual file/dir or unpersisted
// live pane) before writing to it.
func (a *App) ensurePersistedRecord(rec domain.Record) domain.Record {
	switch rec.Kind {
	case "file", "dir":
		return a.ensureFocusedFSRecord(rec)
	case "pane":
		return a.ensurePersistedPaneRecord(rec)
	default:
		return rec
	}
}

// ensurePersistedRef materializes a synthetic ref before a direct property write.
func (a *App) ensurePersistedRef(ref domain.Ref) {
	if a.store == nil || ref.IsZero() {
		return
	}
	if _, err := a.stored(context.Background(), ref); err == nil {
		return
	}
	switch ref.Kind {
	case "pane":
		if p, ok := a.livePane(ref.ID); ok {
			a.ensurePersistedPaneRecord(a.mail.livePaneRecord(p))
		}
	case "file", "dir":
		a.materializeVirtualFS(ref)
	}
}

// livePaneRecord merges a live mux.PaneInfo with its stored pane record so
// Inspector, forms, Focus, and Feed see both user-edited props and live runtime state.
func (m *mail) livePaneRecord(p mux.PaneInfo) domain.Record {
	p = m.lib.enrichPaneInfo(p)
	live := paneToRecord(p)
	waiting := len(m.paneMessages(p.ID))
	if waiting > 0 {
		live.Props["waitingMessages"] = waiting
	}
	saved, ok := m.ui.savedPaneByID(p.ID)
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
	if saved, ok := a.ui.savedPaneByID(id); ok {
		if title := strings.TrimSpace(saved.StringProp("title")); title != "" {
			return title
		}
	}
	if p, ok := a.livePane(id); ok && strings.TrimSpace(p.Title) != "" {
		return p.Title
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

func (l *library) linkedTaskIDs(ref domain.Ref) []string { return l.taskIndex.of(ref) }

func (lib *library) artifactsForPaneOrTask(paneID, taskID string) []domain.Record {
	showCodeFiles := lib.ui.settingBool(domain.CodeFileInArtifactsSetting, false)
	cacheKey := paneID + "\x00" + taskID
	if c := lib.ui.lists(); c != nil {
		if cached, ok := c.cachedArtifacts(cacheKey, showCodeFiles); ok {
			return cached
		}
	}
	var out []domain.Record
	match := func(r domain.Record) bool {
		if paneID != "" && r.StringProp("paneId") == paneID {
			return true
		}
		if taskID != "" && (r.StringProp("taskId") == taskID || slices.Contains(lib.linkedTaskIDs(r.Ref()), taskID)) {
			return true
		}
		return false
	}
	for _, kind := range []string{"decision", "question"} {
		for q := range lib.cachedRecords(kind) {
			if match(q) {
				out = append(out, q)
			}
		}
	}
	for _, pr := range lib.ui.cachedPulls() {
		if match(pr) {
			out = append(out, pr)
		}
	}
	for d := range lib.cachedRecords("document") {
		if !showCodeFiles && domain.ShouldFileAsCodeFile(d) {
			continue
		}
		if match(d) {
			out = append(out, d)
		}
	}
	if showCodeFiles {
		for cf := range lib.cachedRecords(domain.CodeFileKind) {
			if match(cf) {
				out = append(out, cf)
			}
		}
	}
	for _, cx := range lib.ui.cachedContexts() {
		if match(cx) {
			out = append(out, cx)
		}
	}
	for _, l := range lib.ui.listOf("link") {
		if match(l) {
			out = append(out, l)
		}
	}
	for _, sn := range lib.ui.listOf("snippet") {
		if match(sn) {
			out = append(out, sn)
		}
	}
	for sv := range lib.cachedRecords("service") {
		if match(sv) {
			out = append(out, sv)
		}
	}
	for _, v := range lib.ui.listOf("video") {
		if match(v) {
			out = append(out, v)
		}
	}
	sortPinnedStarredFirst(out)
	if c := lib.ui.lists(); c != nil {
		c.setCachedArtifacts(cacheKey, showCodeFiles, out)
	}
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
	return orderTaskTreeWith(tasks, nil)
}

func orderTaskTreeWith(tasks []domain.Record, ranks map[string]int) []domain.Record {
	return domain.BuildTaskTree(tasks, ranks).Records()
}
