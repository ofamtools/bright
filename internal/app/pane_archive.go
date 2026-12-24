package app

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"bright/internal/dispatch"
	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/agents"
)

const defaultPaneSafeArchiveSec = 10

// pendingPaneArchive is a passive record of one delayed pane archive countdown.
type pendingPaneArchive struct {
	paneID    string
	title     string
	prevRun   string
	gen       uint64
	expiresAt time.Time
	timer     *time.Timer
}

// paneArchiver manages cancellable delayed pane archive timers for one App instance.
// Strictly encapsulated: zero exported fields, zero struct embedding.
type paneArchiver struct {
	mu      sync.Mutex
	pending map[string]*pendingPaneArchive
	order   []string
	nextGen uint64
	delay   time.Duration // optional test override; 0 uses ui.pane_safe_archive_sec
	stopped bool
	wg      sync.WaitGroup
}

func newPaneArchiver() *paneArchiver {
	return &paneArchiver{pending: map[string]*pendingPaneArchive{}}
}

func (p *paneArchiver) setDelayOverride(d time.Duration) {
	p.mu.Lock()
	p.delay = d
	p.mu.Unlock()
}

func (p *paneArchiver) delayOverride() time.Duration {
	p.mu.Lock()
	d := p.delay
	p.mu.Unlock()
	return d
}

func (p *paneArchiver) isPending(paneID string) bool {
	if paneID == "" {
		return false
	}
	p.mu.Lock()
	_, ok := p.pending[paneID]
	p.mu.Unlock()
	return ok
}

func (p *paneArchiver) pendingCount() int {
	p.mu.Lock()
	n := len(p.pending)
	p.mu.Unlock()
	return n
}

func (p *paneArchiver) schedule(paneID, title, prevRun string, delay time.Duration, onExpire func(paneID string, gen uint64)) (time.Time, bool) {
	if paneID == "" || delay <= 0 {
		return time.Time{}, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stopped {
		return time.Time{}, false
	}
	if prev, exists := p.pending[paneID]; exists {
		if prev.timer != nil {
			prev.timer.Stop()
		}
		p.removeOrderLocked(paneID)
	}
	p.nextGen++
	gen := p.nextGen
	expiresAt := time.Now().Add(delay)
	entry := &pendingPaneArchive{
		paneID:    paneID,
		title:     title,
		prevRun:   prevRun,
		gen:       gen,
		expiresAt: expiresAt,
	}
	pid := paneID
	entry.timer = time.AfterFunc(delay, func() {
		if onExpire != nil {
			onExpire(pid, gen)
		}
	})
	p.pending[paneID] = entry
	p.order = append(p.order, paneID)
	return expiresAt, true
}

func (p *paneArchiver) cancelLatest() (paneID, title, prevRun string, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for len(p.order) > 0 {
		last := p.order[len(p.order)-1]
		p.order = p.order[:len(p.order)-1]
		entry, exists := p.pending[last]
		if !exists {
			continue
		}
		if entry.timer != nil {
			entry.timer.Stop()
		}
		delete(p.pending, last)
		return entry.paneID, entry.title, entry.prevRun, true
	}
	return "", "", "", false
}

func (p *paneArchiver) claimExpired(paneID string, gen uint64) bool {
	p.mu.Lock()
	if p.stopped {
		p.mu.Unlock()
		return false
	}
	entry, exists := p.pending[paneID]
	if !exists || entry.gen != gen {
		p.mu.Unlock()
		return false
	}
	delete(p.pending, paneID)
	p.removeOrderLocked(paneID)
	p.wg.Add(1)
	p.mu.Unlock()
	return true
}

func (p *paneArchiver) doneExpired() {
	p.wg.Done()
}

func (p *paneArchiver) stop() {
	p.mu.Lock()
	if p.stopped {
		p.mu.Unlock()
		return
	}
	p.stopped = true
	for id, entry := range p.pending {
		if entry.timer != nil {
			entry.timer.Stop()
		}
		delete(p.pending, id)
	}
	p.order = nil
	p.mu.Unlock()
	p.wg.Wait()
}

func (p *paneArchiver) removeOrderLocked(paneID string) {
	out := p.order[:0]
	for _, id := range p.order {
		if id != paneID {
			out = append(out, id)
		}
	}
	p.order = out
}

// paneArchiverTable binds each App to its private paneArchiver without modifying App's struct layout.
type paneArchiverTable struct {
	mu    sync.Mutex
	byApp map[*App]*paneArchiver
}

func newPaneArchiverTable() *paneArchiverTable {
	return &paneArchiverTable{byApp: map[*App]*paneArchiver{}}
}

func (t *paneArchiverTable) get(a *App) *paneArchiver {
	t.mu.Lock()
	defer t.mu.Unlock()
	ar, ok := t.byApp[a]
	if !ok {
		ar = newPaneArchiver()
		t.byApp[a] = ar
	}
	return ar
}

func (t *paneArchiverTable) peek(a *App) *paneArchiver {
	t.mu.Lock()
	ar := t.byApp[a]
	t.mu.Unlock()
	return ar
}

func (t *paneArchiverTable) remove(a *App) *paneArchiver {
	t.mu.Lock()
	ar := t.byApp[a]
	delete(t.byApp, a)
	t.mu.Unlock()
	return ar
}

var paneArchivers = newPaneArchiverTable()

func (a *App) archiver() *paneArchiver {
	return paneArchivers.get(a)
}

// StopPaneArchiver cancels all pending delayed-archive timers for a and waits for any
// in-flight finalizer to finish so shutdown and tests never leak goroutines.
func (a *App) StopPaneArchiver() {
	if ar := paneArchivers.remove(a); ar != nil {
		ar.stop()
	}
}

func (a *App) setPaneArchiveDelayOverride(d time.Duration) {
	a.archiver().setDelayOverride(d)
}

// HasPendingPaneArchive reports whether any pane is awaiting delayed archive kill.
func (a *App) HasPendingPaneArchive() bool {
	ar := paneArchivers.peek(a)
	return ar != nil && ar.pendingCount() > 0
}

// IsPanePendingArchive reports whether paneID is currently in its delayed-archive grace window.
func (a *App) IsPanePendingArchive(paneID string) bool {
	ar := paneArchivers.peek(a)
	return ar != nil && ar.isPending(paneID)
}

func (a *App) paneSafeArchiveSeconds() int {
	if a.store != nil {
		if rec, err := a.store.Get(context.Background(), domain.Ref{Kind: "setting", ID: "ui.pane_safe_archive_sec"}); err == nil {
			if raw, ok := rec.Prop("value"); ok && raw != nil {
				if strings.TrimSpace(domain.FormatValue(raw)) == "0" {
					return 0
				}
				n := formFieldInt(raw)
				if n <= 0 {
					return 0
				}
				return n
			}
		}
	}
	sec := a.settingInt("ui.pane_safe_archive_sec", defaultPaneSafeArchiveSec)
	if sec < 0 {
		return 0
	}
	return sec
}

func (a *App) paneSafeArchiveDuration() (time.Duration, int) {
	sec := a.paneSafeArchiveSeconds()
	if sec <= 0 {
		return 0, 0
	}
	if ar := paneArchivers.peek(a); ar != nil {
		if ov := ar.delayOverride(); ov > 0 {
			return ov, sec
		}
	}
	return time.Duration(sec) * time.Second, sec
}

// HandleSafePaneArchive intercepts Agents-page live pane archive/stop (`d` / `x`) and
// `u` (`record.undo`) to run the 10s delayed archive grace window when ui.pane_safe_archive_sec > 0.
// Wire at the top of App.runAction:
//
//	if handled, err := a.HandleSafePaneArchive(actionID, args); handled { return err }
func (a *App) HandleSafePaneArchive(actionID string, args map[string]any) (bool, error) {
	switch actionID {
	case "record.undo":
		if a.HasPendingPaneArchive() {
			return a.UndoPendingPaneArchive()
		}
		return false, nil
	case "record.delete", "pane.stop":
		if !a.ui.onPage(pageAgents) {
			return false, nil
		}
		if actionID == "record.delete" {
			if domain.Truthy(args["permanent"]) {
				return false, nil
			}
			kind := strings.TrimSpace(domain.FormatValue(args["kind"]))
			if kind != "" && kind != "pane" {
				return false, nil
			}
			if kind == "" {
				if rec, ok := a.focusedRecord(); !ok || rec.Kind != "pane" {
					return false, nil
				}
			}
		}
		paneID := strings.TrimSpace(domain.FormatValue(args["id"]))
		if paneID == "" {
			if rec, ok := a.focusedRecord(); ok && rec.Kind == "pane" {
				paneID = rec.ID
			}
		}
		return a.ArchivePaneSafe(paneID)
	default:
		return false, nil
	}
}

// ArchivePaneSafe enters a cancellable delayed archive for a live pane when
// ui.pane_safe_archive_sec > 0. Returns handled=false when opted out (0) or not live.
func (a *App) ArchivePaneSafe(paneID string) (bool, error) {
	paneID = strings.TrimSpace(paneID)
	if paneID == "" || a.mux == nil {
		return false, nil
	}
	info, live := a.mux.Get(paneID)
	if !live || info.Status == "exited" {
		return false, nil
	}
	delay, sec := a.paneSafeArchiveDuration()
	if delay <= 0 {
		return false, nil
	}

	title := strings.TrimSpace(a.paneTitleByID(paneID))
	if title == "" {
		title = strings.TrimSpace(info.Title)
	}
	if title == "" {
		title = paneID
	}
	prevRun := strings.TrimSpace(info.Status)
	if prevRun == "" {
		prevRun = "idle"
	}

	if pid, attached := a.ui.attachedTerminal(); attached && pid == paneID {
		a.ui.detachTerminal()
	}
	if a.composer != nil && a.composer.Target() == paneID {
		a.composer.SetTarget("")
	}

	if a.store != nil {
		now := time.Now().UTC()
		_, _ = a.store.Upsert(context.Background(), "pane", paneID, map[string]any{
			"title":               title,
			"harness":             info.Harness,
			"model":               info.Model,
			"command":             info.Command,
			"cwd":                 info.Cwd,
			"archived":            true,
			"archivedAt":          now.Format(time.RFC3339),
			"pendingArchive":      true,
			"pendingArchiveUntil": now.Add(delay).Format(time.RFC3339),
		})
	}
	a.refreshCacheIfNeeded()

	ar := a.archiver()
	if _, scheduled := ar.schedule(paneID, title, prevRun, delay, a.finalizePendingPaneArchive); !scheduled {
		return false, nil
	}
	a.tell(pageAgents, page.Settle{})
	a.setStatus(fmt.Sprintf("Archived %s — killing in %ds (press u to undo)", title, sec), false)
	a.markDirty()
	return true, nil
}

// UndoPendingPaneArchive cancels the most recent delayed pane archive, restores the pane
// record (`archived: false`), and focuses it back on Agents immediately.
func (a *App) UndoPendingPaneArchive() (bool, error) {
	ar := paneArchivers.peek(a)
	if ar == nil {
		return false, nil
	}
	paneID, title, prevRun, ok := ar.cancelLatest()
	if !ok {
		return false, nil
	}

	runStatus := prevRun
	if a.mux != nil {
		if info, live := a.mux.Get(paneID); live && strings.TrimSpace(info.Status) != "" {
			runStatus = info.Status
		}
	}
	if runStatus == "" {
		runStatus = "idle"
	}

	if a.store != nil {
		_, err := a.store.Upsert(context.Background(), "pane", paneID, map[string]any{
			"archived":            false,
			"archivedAt":          "",
			"pendingArchive":      false,
			"pendingArchiveUntil": "",
			"runStatus":           runStatus,
		})
		if err != nil {
			a.setStatus("Restore failed: "+err.Error(), true)
			return true, err
		}
	}
	a.refreshCacheIfNeeded()
	a.tell(pageAgents, agents.Jump(paneID))
	a.tell(pageAgents, agents.Terminals())
	a.setStatus("Restored "+title, false)
	a.markDirty()
	return true, nil
}

func (a *App) finalizePendingPaneArchive(paneID string, gen uint64) {
	ar := paneArchivers.peek(a)
	if ar == nil || !ar.claimExpired(paneID, gen) {
		return
	}
	defer ar.doneExpired()

	if a.mux != nil {
		_ = a.mux.Stop(paneID)
	}
	if a.store != nil {
		_, _ = a.store.Upsert(context.Background(), "pane", paneID, map[string]any{
			"archived":            true,
			"archivedAt":          time.Now().UTC().Format(time.RFC3339),
			"pendingArchive":      false,
			"pendingArchiveUntil": "",
			"runStatus":           "archived",
		})
	}
	a.markDirty()
}

// --- Companion Shell & $EDITOR Pane Spawning ---

func resolveCompanionEditor(getenv func(string) string, lookPath func(string) (string, error)) string {
	if getenv != nil {
		if ed := strings.TrimSpace(getenv("EDITOR")); ed != "" {
			return ed
		}
	}
	if lookPath != nil {
		for _, candidate := range []string{"nvim", "vim", "vi"} {
			if _, err := lookPath(candidate); err == nil {
				return candidate
			}
		}
	}
	return "vi"
}

func resolveEditorCommand() string {
	return resolveCompanionEditor(os.Getenv, exec.LookPath)
}

func companionEditorLabel(cmd string) string {
	fields := strings.Fields(strings.TrimSpace(cmd))
	if len(fields) == 0 {
		return "editor"
	}
	base := filepath.Base(fields[0])
	if base == "" || base == "." || base == "/" {
		return fields[0]
	}
	return base
}

func (a *App) projectCwdByID(ctx context.Context, projectID string) string {
	projectID = strings.TrimSpace(projectID)
	if projectID == "" {
		return ""
	}
	if a.store != nil {
		if proj, err := a.store.Get(ctx, domain.Ref{Kind: "project", ID: projectID}); err == nil {
			if cwd := strings.TrimSpace(proj.StringProp("cwd")); cwd != "" {
				return cwd
			}
			if dirs := domain.Strings(proj.Props["dirs"]); len(dirs) > 0 && strings.TrimSpace(dirs[0]) != "" {
				return strings.TrimSpace(dirs[0])
			}
		}
		if rels, err := a.store.Related(ctx, domain.Ref{Kind: "project", ID: projectID}, ""); err == nil {
			for _, rel := range rels {
				other := rel.From
				if other.Kind == "project" && other.ID == projectID {
					other = rel.To
				}
				if other.Kind != "dir" {
					continue
				}
				if dirRec, derr := a.store.Get(ctx, other); derr == nil && !dirRec.BoolProp("archived") {
					if p := strings.TrimSpace(dirRec.StringProp("path")); p != "" {
						return p
					}
					if p := strings.TrimSpace(dirRec.StringProp("cwd")); p != "" {
						return p
					}
				}
			}
		}
	}
	for _, proj := range a.ui.cachedProjects() {
		if proj.ID != projectID {
			continue
		}
		if cwd := strings.TrimSpace(proj.StringProp("cwd")); cwd != "" {
			return cwd
		}
		if dirs := domain.Strings(proj.Props["dirs"]); len(dirs) > 0 && strings.TrimSpace(dirs[0]) != "" {
			return strings.TrimSpace(dirs[0])
		}
	}
	for _, dirRec := range a.ui.cachedDirs() {
		if dirRec.StringProp("projectId") != projectID || dirRec.BoolProp("archived") {
			continue
		}
		if p := strings.TrimSpace(dirRec.StringProp("path")); p != "" {
			return p
		}
		if p := strings.TrimSpace(dirRec.StringProp("cwd")); p != "" {
			return p
		}
	}
	return ""
}

func (a *App) linkedProjectIDsFor(ctx context.Context, refs ...domain.Ref) []string {
	seen := map[string]bool{}
	var out []string
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		out = append(out, id)
	}
	for _, ref := range refs {
		if ref.IsZero() {
			continue
		}
		if ref.Kind == "project" {
			add(ref.ID)
			continue
		}
		for _, p := range a.projectsForRecord(ref) {
			add(p.ID)
		}
		if a.store != nil {
			if rec, err := a.store.Get(ctx, ref); err == nil {
				add(rec.StringProp("projectId"))
			}
			if rels, err := a.store.Related(ctx, ref, "in_project"); err == nil {
				for _, rel := range rels {
					if rel.To.Kind == "project" {
						add(rel.To.ID)
					} else if rel.From.Kind == "project" {
						add(rel.From.ID)
					}
				}
			}
		}
	}
	add(a.activeProjectID())
	return out
}

// resolveCompanionContext resolves (parentPaneID, taskID, projectID, cwd) for a companion
// shell or editor pane in strict precedence order:
// focused live pane cwd -> focused task cwd -> linked project cwd -> current working directory.
func (a *App) resolveCompanionContext(target domain.Record) (parentPaneID, taskID, projectID, cwd string) {
	ctx := context.Background()
	if target.Ref().IsZero() {
		if rec, ok := a.focusedRecord(); ok {
			target = rec
		}
	}

	switch target.Kind {
	case "pane":
		parentPaneID = target.ID
		taskID = strings.TrimSpace(target.StringProp("taskId"))
		projectID = strings.TrimSpace(target.StringProp("projectId"))
	case "task":
		taskID = target.ID
		projectID = strings.TrimSpace(target.StringProp("projectId"))
	case "turn":
		parentPaneID = strings.TrimSpace(target.StringProp("paneId"))
		taskID = strings.TrimSpace(target.StringProp("taskId"))
		projectID = strings.TrimSpace(target.StringProp("projectId"))
	case "project":
		projectID = target.ID
	default:
		parentPaneID = strings.TrimSpace(target.StringProp("paneId"))
		taskID = strings.TrimSpace(target.StringProp("taskId"))
		projectID = strings.TrimSpace(target.StringProp("projectId"))
	}

	// 1. Focused live pane CWD (falling back to stored pane metadata).
	if parentPaneID != "" {
		if a.mux != nil {
			if info, ok := a.mux.Get(parentPaneID); ok {
				if c := strings.TrimSpace(info.Cwd); c != "" {
					cwd = c
				}
				if taskID == "" {
					taskID = strings.TrimSpace(info.TaskID)
				}
				if projectID == "" {
					projectID = strings.TrimSpace(info.ProjectID)
				}
			}
		}
		if cwd == "" && target.Kind == "pane" {
			cwd = strings.TrimSpace(target.StringProp("cwd"))
		}
		if a.store != nil {
			if rec, err := a.store.Get(ctx, domain.Ref{Kind: "pane", ID: parentPaneID}); err == nil {
				if cwd == "" {
					cwd = strings.TrimSpace(rec.StringProp("cwd"))
				}
				if taskID == "" {
					taskID = strings.TrimSpace(rec.StringProp("taskId"))
				}
				if projectID == "" {
					projectID = strings.TrimSpace(rec.StringProp("projectId"))
				}
			}
		}
	}

	// 2. Focused task CWD.
	if cwd == "" && taskID != "" {
		if target.Kind == "task" {
			cwd = strings.TrimSpace(target.StringProp("cwd"))
		}
		if a.store != nil {
			if rec, err := a.store.Get(ctx, domain.Ref{Kind: "task", ID: taskID}); err == nil {
				if cwd == "" {
					cwd = strings.TrimSpace(rec.StringProp("cwd"))
				}
				if projectID == "" {
					projectID = strings.TrimSpace(rec.StringProp("projectId"))
				}
			}
		}
	}

	// 3. Linked project CWD.
	projCandidates := make([]string, 0, 4)
	if projectID != "" {
		projCandidates = append(projCandidates, projectID)
	}
	var refs []domain.Ref
	if !target.Ref().IsZero() {
		refs = append(refs, target.Ref())
	}
	if parentPaneID != "" {
		refs = append(refs, domain.Ref{Kind: "pane", ID: parentPaneID})
	}
	if taskID != "" {
		refs = append(refs, domain.Ref{Kind: "task", ID: taskID})
	}
	projCandidates = append(projCandidates, a.linkedProjectIDsFor(ctx, refs...)...)
	for _, pid := range projCandidates {
		if projectID == "" {
			projectID = pid
		}
		if cwd == "" {
			if pcwd := a.projectCwdByID(ctx, pid); pcwd != "" {
				cwd = pcwd
				projectID = pid
				break
			}
		}
	}

	// 4. Current working directory fallback.
	if cwd == "" {
		if wd, err := os.Getwd(); err == nil {
			cwd = wd
		}
	}
	if cwd != "" {
		cwd = domain.ResolveCwd(cwd)
	}
	return parentPaneID, taskID, projectID, cwd
}

func (a *App) spawnCompanionShell(paneOrTask domain.Record) (domain.Record, error) {
	return a.spawnCompanionPaneFor(paneOrTask, false)
}

func (a *App) spawnCompanionEditor(paneOrTask domain.Record) (domain.Record, error) {
	return a.spawnCompanionPaneFor(paneOrTask, true)
}

func (a *App) spawnCompanionPaneFor(paneOrTask domain.Record, editor bool) (domain.Record, error) {
	if a.dispatcher == nil {
		err := fmt.Errorf("dispatcher unavailable")
		a.setStatus(err.Error(), true)
		return domain.Record{}, err
	}
	parentPaneID, taskID, projectID, cwd := a.resolveCompanionContext(paneOrTask)

	parentLabel := ""
	if parentPaneID != "" {
		parentLabel = strings.TrimSpace(a.paneTitleByID(parentPaneID))
	} else if taskID != "" {
		parentLabel = strings.TrimSpace(a.taskTitleByID(taskID))
	}

	args := map[string]any{
		"harness":       "shell",
		"cwd":           cwd,
		"_skipLaneWarn": true,
	}
	if parentPaneID != "" {
		args["parentId"] = parentPaneID
	}
	if taskID != "" {
		args["taskId"] = taskID
	}
	if projectID != "" {
		args["projectId"] = projectID
	}

	kindLabel := "shell"
	if editor {
		edCmd := resolveEditorCommand()
		edLabel := companionEditorLabel(edCmd)
		kindLabel = edLabel
		args["command"] = edCmd
		if parentLabel != "" {
			args["title"] = fmt.Sprintf("%s · %s", edLabel, truncateTitle(parentLabel, 24))
		} else {
			args["title"] = "Editor · " + edLabel
		}
	} else {
		if parentLabel != "" {
			args["title"] = "Shell · " + truncateTitle(parentLabel, 24)
		} else {
			args["title"] = "Shell"
		}
	}

	res, err := a.dispatcher.Execute(context.Background(), "pane.spawn", args)
	if err != nil {
		a.setStatus("Companion "+kindLabel+" failed: "+err.Error(), true)
		return domain.Record{}, err
	}
	a.reloadCache()

	rec, _ := res.Data.(domain.Record)
	if rec.ID != "" {
		if !a.stayOnTasksOnSpawn() {
			a.switchPage(pageAgents)
			a.tell(pageAgents, agents.Jump(rec.ID))
			if a.mux != nil {
				if _, live := a.mux.Get(rec.ID); live {
					a.attachLivePane(rec.ID)
				}
			}
		} else {
			a.tell(pageAgents, agents.Jump(rec.ID))
		}
	}
	a.setStatus(fmt.Sprintf("Opened companion %s in %s", kindLabel, cwd), false)
	a.markDirty()
	return rec, nil
}

// SpawnCompanionPane spawns a companion shell (editor=false) or $EDITOR (editor=true) child
// pane rooted in the active agent pane / task / project CWD and focuses or attaches it.
// Wire in App.handleUIAction (or App.runAction UIEffect):
//
//	case "pane.spawn_shell":  res, err := a.SpawnCompanionPane(false); return res, true, err
//	case "pane.spawn_editor": res, err := a.SpawnCompanionPane(true);  return res, true, err
func (a *App) SpawnCompanionPane(editor bool) (dispatch.Result, error) {
	actionID := "pane.spawn_shell"
	if editor {
		actionID = "pane.spawn_editor"
	}
	target, _ := a.focusedRecord()
	rec, err := a.spawnCompanionPaneFor(target, editor)
	if err != nil {
		return dispatch.Result{ActionID: actionID}, err
	}
	msg := fmt.Sprintf("Opened companion shell (%s)", rec.ID)
	if editor {
		msg = fmt.Sprintf("Opened companion %s (%s)", companionEditorLabel(resolveEditorCommand()), rec.ID)
	}
	return dispatch.Result{ActionID: actionID, Message: msg, Data: rec}, nil
}
