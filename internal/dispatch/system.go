package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"ofam.dev/mabuchii/internal/coordination"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-hostkit/sysmon"
	"ofam.dev/o-hostkit/sysstats"
)

const (
	// systemSizes is the file with the last known sizes, next to the database. They are not
	// records: a measurement is worth nothing once there is a newer one.
	systemSizes = "system-sizes.json"
	systemRows  = 20 // rows of each part on the command line
	// systemYes is the answer to an agent's question that leads to the real question.
	systemYes = "Show it to me first"
	systemNo  = "Leave it alone"
)

// systemDesk measures the computer and remembers which worktrees can go, because asking git
// about all of them takes too long to do each time.
type systemDesk struct {
	monitor *sysmon.Monitor
	mu      sync.Mutex
	trees   []sysmon.Place
	looked  bool

	allowFile string
	allowed   map[string]sysmon.Consent // by source, only for a database in memory
}

func (s *systemDesk) use(m *sysmon.Monitor, allowFile string) { s.monitor, s.allowFile = m, allowFile }

func (s *systemDesk) watching() *sysmon.Monitor { return s.monitor }

func (s *systemDesk) known() ([]sysmon.Place, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.trees, s.looked
}

func (s *systemDesk) keep(trees []sysmon.Place) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.trees, s.looked = trees, true
}

// UseMachine says which computer the system actions look at. Tests give one that is made up.
func (d *Dispatcher) UseMachine(m sysmon.Machine) {
	d.system.use(sysmon.New(m, d.systemFile(systemSizes)), d.systemFile(systemAllowed))
}

// SystemView is what uses the computer now, with the last known sizes on the disk.
func (d *Dispatcher) SystemView(ctx context.Context) (domain.SystemView, error) {
	look, err := d.systemLook(ctx)
	if err != nil {
		return domain.SystemView{}, err
	}
	trees, _ := d.system.known()
	disk, err := d.systemDisk(ctx, trees)
	if err != nil {
		return domain.SystemView{}, err
	}
	view := d.system.watching().View(ctx, look, disk)
	steps, err := d.stepsRow(ctx)
	if err != nil {
		view.Problems = append(view.Problems, "The old steps in the history cannot be read: "+err.Error())
	} else {
		view.Rows = append(view.Rows, steps)
	}
	return view, nil
}

// SystemSizesDue reports whether MeasureSystem has something to do.
func (d *Dispatcher) SystemSizesDue(ctx context.Context) bool {
	trees, looked := d.system.known()
	disk, err := d.systemDisk(ctx, trees)
	return err == nil && (!looked || d.system.watching().Due(disk, time.Now()))
}

// MeasureSystem measures the sizes on the disk again. It can take a minute.
func (d *Dispatcher) MeasureSystem(ctx context.Context, force bool) error {
	trees, _, err := d.systemTrees(ctx)
	if err != nil {
		return err
	}
	d.system.keep(trees)
	disk, err := d.systemDisk(ctx, trees)
	if err != nil {
		return err
	}
	d.system.watching().Measure(ctx, disk, time.Now(), force)
	return ctx.Err()
}

// PlanSystem says exactly what an action would do. It changes nothing.
func (d *Dispatcher) PlanSystem(ctx context.Context, ask domain.SystemAsk) (domain.SystemPlan, error) {
	if ask.Row == domain.HistoryStepsRow {
		return d.planSteps(ctx, ask)
	}
	if ask.Verb == domain.SystemAllow || ask.Verb == domain.SystemRevoke {
		plan, _, err := d.planConsent(ctx, ask)
		return plan, err
	}
	look, disk, err := d.systemNow(ctx, ask)
	if err != nil {
		return domain.SystemPlan{}, err
	}
	return d.system.watching().Plan(ctx, look, disk, ask)
}

// DoSystem carries out a plan that the owner said yes to. No action of the catalog leads here:
// only the question on the screen does.
func (d *Dispatcher) DoSystem(ctx context.Context, plan domain.SystemPlan) (domain.SystemDone, error) {
	if plan.Ask.Row == domain.HistoryStepsRow {
		return d.doSteps(ctx, plan)
	}
	if plan.Ask.Verb == domain.SystemAllow || plan.Ask.Verb == domain.SystemRevoke {
		return d.doConsent(ctx, plan)
	}
	look, disk, err := d.systemNow(ctx, plan.Ask)
	if err != nil {
		return domain.SystemDone{}, err
	}
	return d.system.watching().Do(ctx, look, disk, plan)
}

// systemNow reads everything again for one action. Git is asked only when it is about a worktree.
func (d *Dispatcher) systemNow(ctx context.Context, ask domain.SystemAsk) (sysmon.Look, sysmon.Disk, error) {
	look, err := d.systemLook(ctx)
	if err != nil || ask.Row == "" {
		return look, sysmon.Disk{}, err
	}
	var trees []sysmon.Place
	if strings.HasPrefix(ask.Row, domain.SystemMabuchii+":") {
		var busy map[string]string
		if trees, busy, err = d.systemTrees(ctx); err != nil {
			return look, sysmon.Disk{}, err
		}
		if who := busy[strings.TrimPrefix(ask.Row, domain.SystemMabuchii+":")]; who != "" {
			return look, sysmon.Disk{}, fmt.Errorf("this worktree is in use, so it stays: %s", who)
		}
	}
	disk, err := d.systemDisk(ctx, trees)
	return look, disk, err
}

func (d *Dispatcher) systemLook(ctx context.Context) (sysmon.Look, error) {
	set := func(id string, fallback int) time.Duration {
		n := d.store.SettingInt(ctx, id, fallback)
		if n < 0 {
			n = fallback
		}
		return time.Duration(n)
	}
	look := sysmon.Look{
		Now: time.Now(), Self: os.Getpid(), UID: os.Getuid(),
		SystemPaths: sysmon.Folders(d.store.SettingString(ctx, domain.SystemOwnSetting, "")),
		TempPaths:   sysmon.Folders(d.store.SettingString(ctx, domain.SystemTempSetting, "")),
		Quiet:       set(domain.SystemQuietSetting, 10) * time.Minute,
		LeftoverAge: set(domain.SystemLeftoverSetting, 60) * time.Minute,
		StopWait:    max(1, set(domain.SystemWaitSetting, 8)) * time.Second,
		HideSecrets: domain.HideSecrets,
	}
	for name := range strings.SplitSeq(strings.ToLower(d.store.SettingString(ctx, domain.SystemWaitsSetting, "")), ",") {
		if name = strings.TrimSpace(name); name != "" {
			look.Waits = append(look.Waits, name)
		}
	}
	look.KeepPaths, look.KeepProblem = d.systemKept(ctx)
	look.Agents = d.agentPrograms(ctx)
	if d.mux != nil {
		if daemon, ok := d.mux.(interface{ DaemonPID() int }); ok {
			look.Daemon = daemon.DaemonPID()
		}
		for _, p := range d.mux.List() {
			if !p.Alive {
				continue
			}
			pane := sysmon.Pane{ID: p.ID, Title: cmp.Or(d.paneRecord(ctx, p.ID).Title(), p.Title, "a pane"), Agent: p.Harness, TaskID: p.TaskID, PID: p.PID, Working: p.Status != "idle"}
			if p.TaskID != "" {
				task, _ := d.store.Get(ctx, domain.Ref{Kind: "task", ID: p.TaskID})
				pane.Task = task.StringProp("title")
			}
			look.Panes = append(look.Panes, pane)
		}
	}
	services, err := d.store.List(ctx, domain.Query{Kind: "service"})
	if err != nil {
		return look, err
	}
	for _, rec := range services {
		if rec.StringProp("status") == "running" {
			look.Services = append(look.Services, sysmon.Service{Title: rec.Title(), PID: rec.IntProp("pid"), Port: rec.StringProp("port")})
		}
	}
	return look, nil
}

// systemKept reads which folders are kept. When that is not known for sure, nothing may be freed.
func (d *Dispatcher) systemKept(ctx context.Context) ([]string, string) {
	rec, err := d.store.Get(ctx, domain.Ref{Kind: "setting", ID: domain.SystemKeepSetting})
	kept, badly := sysmon.KeptFolders(rec.StringProp("value"))
	if err = cmp.Or(err, badly); err != nil {
		return kept, "Nothing is freed: the setting " + domain.SystemKeepSetting + " cannot be used (" + err.Error() + ")"
	}
	return kept, ""
}

// agentPrograms are the names of the programs of every agent that Mabuchii can start, not of shells.
func (d *Dispatcher) agentPrograms(ctx context.Context) []string {
	var out []string
	for _, h := range mux.SupportedHarnesses() {
		if h.ID != "shell" {
			out = append(out, h.Binary)
		}
	}
	recs, _ := d.store.List(ctx, domain.Query{Kind: "harness"}) // the built-in ones are known anyway
	for _, rec := range recs {
		if name := filepath.Base(rec.StringProp("binary")); rec.ID != "shell" && name != "." {
			out = append(out, name)
		}
	}
	return out
}

// systemDisk is every tool that knows about sizes, and the places that Mabuchii knows by itself.
func (d *Dispatcher) systemDisk(ctx context.Context, trees []sysmon.Place) (sysmon.Disk, error) {
	var disk sysmon.Disk
	var err error
	if disk.Sources, disk.Tools, err = d.systemTools(ctx); err != nil {
		return disk, err
	}
	if db := d.store.Path(); filepath.IsAbs(db) {
		dir := filepath.Dir(db)
		own := []sysmon.Place{
			{ID: "database", Name: "Mabuchii's database", Purpose: "Every task, pane, turn and setting", Paths: []string{db, db + "-wal", db + "-shm"}, Keep: "It holds everything you did in Mabuchii"},
			{ID: "runs", Name: "Job folders", Purpose: "What the jobs of pipelines made", Paths: []string{filepath.Dir(pipeline.RunArtifactsDir(d.store, "x"))}, Keep: "Results of jobs cannot be made again"},
			{ID: "attachments", Name: "Attachments", Purpose: "Pictures and files that you pasted", Paths: []string{filepath.Join(dir, "attachments")}, Keep: "They cannot be made again"},
		}
		for _, p := range own {
			p.Paths = slices.DeleteFunc(p.Paths, func(path string) bool { _, err := os.Lstat(path); return err != nil })
			if len(p.Paths) > 0 {
				disk.Places = append(disk.Places, p)
				disk.Data = append(disk.Data, p.Paths...)
			}
		}
	}
	disk.Places = append(disk.Places, trees...)
	return disk, nil
}

// systemTrees are the worktrees that are merged, have nothing uncommitted and where nobody
// works. busy has the others of them, by the ID of their place, with who works there.
func (d *Dispatcher) systemTrees(ctx context.Context) (out []sysmon.Place, busy map[string]string, err error) {
	recs, err := coordination.Load(ctx, d.store, d.PaneOpen())
	if err != nil {
		return nil, nil, err
	}
	var ids []string
	for _, repo := range recs.Checkouts(ctx) {
		for _, t := range repo.Trees {
			if t.Branch == "" || t.Branch == "no branch" || repo.Path == "" || t.Path == "" { // git cannot say if its work is safe
				continue
			}
			if t.Main || t.Removed || !t.Merged || t.Edits != 0 || len(t.Panes) > 0 || d.paneInside(t.Path) {
				continue
			}
			if _, err := os.Stat(t.Path); err != nil {
				continue
			}
			p := sysmon.Place{
				ID: "worktree-" + t.ID, Name: t.Branch, Purpose: "Worktree of " + t.Repo + ", its work is merged", Paths: []string{t.Path},
				Rebuild: "Its work is merged, and nobody works in it", Loses: "The folder and the branch go. The commits stay in " + cmp.Or(t.MergedInto, repo.Branch, "the main branch") + ".",
				Clear: func(ctx context.Context) error {
					if err := headLanded(ctx, d.store, t.ID, repo.Path, t); err != nil {
						return err
					}
					_, err := pipeline.CleanupWorktreeNow(ctx, d.store, t.ID, false)
					return err
				},
			}
			p.Careful = lostWithTree(ctx, t.Path)
			if p.Careful == "" && len(t.Lanes) > 0 {
				p.Careful = "A lane for it is still open"
			}
			out, ids = append(out, p), append(ids, t.ID)
		}
	}
	// When this cannot be read, the checks above decide alone, as the removal has its own.
	atWork, _ := recs.AtWork(ctx, d.where, ids...)
	busy = map[string]string{}
	for id, who := range atWork {
		busy["worktree-"+id] = who
	}
	return slices.DeleteFunc(out, func(p sysmon.Place) bool { return busy[p.ID] != "" }), busy, nil
}

// headLanded asks git, right before a worktree goes, if what is really checked out there is on the
// branch, and if that is in the base branch. A record can be older than the last commit.
func headLanded(ctx context.Context, st *store.Store, id, repo string, t domain.WorkTree) error {
	rec, err := st.Get(ctx, domain.Ref{Kind: "worktree", ID: id})
	if err != nil {
		return err
	}
	base := cmp.Or(strings.TrimSpace(rec.StringProp("baseBranch")), "main")
	git := func(args ...string) (string, error) {
		out, err := sysmon.Host{}.Run(ctx, append([]string{"git", "-C"}, args...))
		return strings.TrimSpace(string(out)), err
	}
	on, err := git(t.Path, "symbolic-ref", "--short", "HEAD")
	if err != nil || on != t.Branch {
		return fmt.Errorf("%s has %s checked out, not %s, so it stays", domain.ShortCwd(t.Path), cmp.Or(on, "no branch"), t.Branch)
	}
	head, err := git(t.Path, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	if _, err := git(repo, "merge-base", "--is-ancestor", head, "refs/heads/"+base); err != nil {
		return fmt.Errorf("its last commit is not in %s, so it stays", base)
	}
	return nil
}

func (d *Dispatcher) paneInside(dir string) bool {
	return d.mux != nil && slices.ContainsFunc(d.mux.List(), func(p mux.PaneInfo) bool {
		cwd := domain.ResolveCwd(p.Cwd)
		return p.Alive && (cwd == dir || strings.HasPrefix(cwd, dir+"/"))
	})
}

// lostWithTree names what git would remove without a word: the files that it ignores.
func lostWithTree(ctx context.Context, dir string) string {
	out, err := sysmon.Host{}.Run(ctx, []string{"git", "-C", dir, "ls-files", "--others", "--ignored", "--exclude-standard", "--directory"})
	if err != nil {
		return "Git does not say what else is in it"
	}
	names := strings.Fields(strings.ReplaceAll(strings.TrimSpace(string(out)), " ", "_"))
	switch {
	case len(names) == 0:
		return ""
	case len(names) > 3:
		return fmt.Sprintf("Files that git ignores go too: %s and %d more", strings.Join(names[:3], ", "), len(names)-3)
	}
	return "Files that git ignores go too: " + strings.Join(names, ", ")
}

func (d *Dispatcher) dispatchSystem(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	switch actionID {
	case "system.status":
		view := domain.SystemView{At: time.Now(), Meters: d.systemMeters(ctx)}
		return Result{ActionID: actionID, Message: "Measured now", Data: view}, nil
	case "system.list":
		return d.listSystem(ctx, args)
	case "system.history_steps":
		return d.showSteps(ctx, actionID)
	}
	ask := domain.SystemAsk{Verb: strings.TrimPrefix(actionID, "system."), Row: strArg(args, "row"), PID: intArg(args, "pid")}
	if at := strArg(args, "started"); at != "" {
		var err error
		if ask.Started, err = time.Parse(time.RFC3339, at); err != nil {
			return Result{}, fmt.Errorf("started is not a time like 2026-01-31T15:04:05Z: %w", err)
		}
	}
	if ask.Verb == domain.SystemStop && ask.PID <= 0 {
		return Result{}, errors.New("say which program with pid")
	}
	if ask.Verb == domain.SystemStop && boolArg(args, "force", false) {
		ask.Verb = domain.SystemKill
	}
	if ask.Verb != domain.SystemStop && ask.Verb != domain.SystemKill && ask.Row == "" {
		return Result{}, errors.New("say which place with row: system.list names them")
	}
	if d.byOwner(ctx) {
		if handled, err := d.showSystemAsk(ask, ""); handled || err != nil {
			return Result{ActionID: actionID, Message: "Looking at it"}, err
		}
	}
	return d.askOwnerSystem(ctx, actionID, ask)
}

// showSystemAsk opens the question for the owner on the screen, if there is one.
func (d *Dispatcher) showSystemAsk(ask domain.SystemAsk, question string) (bool, error) {
	d.mu.RLock()
	hook := d.uiHook
	d.mu.RUnlock()
	if hook == nil {
		return false, nil
	}
	_, handled, err := hook("system.ask", map[string]any{"ask": ask, "question": question})
	return handled, err
}

// askOwnerSystem leaves a question for the owner. Nothing happens until the owner answered it, saw
// the facts of that moment, and said yes to those.
func (d *Dispatcher) askOwnerSystem(ctx context.Context, actionID string, ask domain.SystemAsk) (Result, error) {
	plan, err := d.PlanSystem(ctx, ask)
	if err != nil {
		return Result{}, err
	}
	title := map[string]string{
		domain.SystemAllow: "Let %s run its commands?", domain.SystemRevoke: "Take back your yes to %s?",
		domain.SystemStop: "Stop %s?", domain.SystemKill: "End %s by force?", domain.SystemFree: "Free %s?", domain.SystemTrim: "Trim %s?",
	}[ask.Verb]
	res, err := d.Execute(ctx, "decision.ask", map[string]any{
		"title": cmp.Or(plan.Title, fmt.Sprintf(title, plan.Row.Name)), "details": plan.Head + "\n\n" + plan.Text,
		"choices": []any{systemYes, systemNo}, "paneId": d.currentStorePaneID(ctx),
	})
	if err != nil {
		return res, err
	}
	rec, ok := res.Data.(domain.Record)
	if !ok {
		return res, errors.New("the question was not saved")
	}
	asked := map[string]any{"wants": plan.Ask.Verb}
	if plan.Ask.PID > 0 {
		asked["programId"], asked["programStarted"] = plan.Ask.PID, plan.Ask.Started.Format(time.RFC3339)
	} else {
		asked["placeId"] = plan.Ask.Row
	}
	if rec, err = d.store.Patch(ctx, rec.Ref(), asked); err != nil {
		return Result{}, err
	}
	return Result{ActionID: actionID, Message: "Nothing was done yet. The owner is asked on the Decisions page, and the answer comes to your pane", Done: rec}, nil
}

// answersSystemAsk opens the real question when the owner wants to see it. An answer that did not
// come from the owner's own keys is an answer like any other, and does nothing here.
func (d *Dispatcher) answersSystemAsk(ctx context.Context, rec domain.Record) bool {
	ask := domain.SystemAsk{Verb: rec.StringProp("wants"), Row: rec.StringProp("placeId"), PID: rec.IntProp("programId")}
	if ask.Verb == "" || rec.StringProp("answer") != systemYes || !d.byOwner(ctx) {
		return false
	}
	ask.Started, _ = time.Parse(time.RFC3339, rec.StringProp("programStarted"))
	if ask.PID > 0 && ask.Started.IsZero() { // without it, another program could have the pid now
		return false
	}
	handled, err := d.showSystemAsk(ask, rec.ID)
	return handled && err == nil
}

// SystemAnswered tells the agent that asked what came of it.
func (d *Dispatcher) SystemAnswered(ctx context.Context, questionID, text string) error {
	if questionID == "" {
		return nil
	}
	rec, err := d.store.Patch(ctx, domain.Ref{Kind: "question", ID: questionID}, map[string]any{"answer": text, "status": "answered"})
	if err != nil || rec.StringProp("paneId") == "" || d.mux == nil {
		return err
	}
	_, err = d.answerQuestion(ctx, rec, PaneText{Text: text, TaskID: rec.StringProp("taskId")})
	return err
}

func (d *Dispatcher) systemMeters(ctx context.Context) []domain.SystemMeter {
	s := sysstats.New(0)
	first := s.SampleOnce(ctx) // the processor needs two readings
	select {
	case <-ctx.Done():
	case <-time.After(300 * time.Millisecond):
		first = s.SampleOnce(ctx)
	}
	return sysmon.Meters(first, 80, 92)
}

func (d *Dispatcher) listSystem(ctx context.Context, args map[string]any) (Result, error) {
	part := strArg(args, "part")
	if _, looked := d.system.known(); !looked && (part == "" || part == domain.PartDisk) {
		trees, _, err := d.systemTrees(ctx)
		if err != nil {
			return Result{}, err
		}
		d.system.keep(trees)
	}
	if boolArg(args, "fresh", false) {
		if err := d.MeasureSystem(ctx, true); err != nil {
			return Result{}, err
		}
	}
	view, err := d.SystemView(ctx)
	if err != nil {
		return Result{}, err
	}
	limit := cmp.Or(intArg(args, "limit"), systemRows)
	list := domain.SystemList{View: view, Parts: map[string][]domain.SystemRow{}}
	for _, p := range []string{domain.PartCPU, domain.PartMemory, domain.PartDisk} {
		if part == "" || part == p {
			rows := view.Of(p)
			list.Parts[p] = rows[:min(limit, len(rows))]
		}
	}
	list.Rows = nil
	return Result{ActionID: "system.list", Message: "Measured " + view.At.Format("15:04:05"), Data: list, Warnings: view.Problems}, nil
}
