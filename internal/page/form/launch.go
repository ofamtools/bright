package form

import (
	"cmp"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/o-edit/textedit"
)

const (
	launchRowProfile = 0
	launchRowProject = 1
	launchRowCwd     = 2
	launchRowPrompt  = 3
)

// LaunchPreviewInput carries the live Launch dialog selection used to build
// the exact final prompt that will be sent when launching.
type LaunchPreviewInput struct {
	ProfileID      string
	Harness        string
	ProjectID      string
	ProjectTitle   string
	ProjectCleared bool
	Cwd            string
	Prompt         string
}

// LaunchAsk configures the reusable horizontal noun-icon launch picker dialog
// for selecting (or creating via `+`) an agent profile, project, and cwd.
type LaunchAsk struct {
	Title           string
	Subtitle        string
	Prompt          string
	PromptPreview   func(LaunchPreviewInput) string
	AllowPromptEdit bool
	PromptRequired  bool // a blank prompt is not confirmed
	ProfileID       string
	ProjectID       string
	ProjectCleared  bool // the user chose no project; counts only when ProjectID is empty
	Cwd             string
	OffLimits       map[string]string
}

// LaunchConfirmed is emitted via page.Result when the user confirms the launch dialog.
// ProjectCleared says that the user took the project away, so none is to be filled in. Prompt
// is the whole text as confirmed, also when nothing is left of it.
type LaunchConfirmed struct {
	ProfileID      string
	ProjectID      string
	ProjectCleared bool
	Cwd            string
	Prompt         string
}

// LaunchCreate is emitted via page.Result when the user activates `+` on a strip
// to open the custom creation form for that noun (`profile`, `project`, or `dir`).
type LaunchCreate struct {
	Kind      string
	ProjectID string
}

// LaunchCancelled is emitted via page.Result when the user cancels the launch dialog.
type LaunchCancelled struct{}

// Typed commands delivered to Launch via page.Update.
type (
	LaunchSelect struct {
		Kind  string
		Value string
	}
	LaunchErr struct {
		Msg string
	}
)

// SelectLaunchItem tells an open Launch dialog to select and focus a newly created
// profile, project, or directory path.
func SelectLaunchItem(kind, idOrPath string) page.Update {
	return page.Update{Value: LaunchSelect{Kind: kind, Value: idOrPath}}
}

// SetLaunchError sets or clears the footer error message on an open Launch dialog.
func SetLaunchError(msg string) page.Update {
	return page.Update{Value: LaunchErr{Msg: msg}}
}

// Launch is the reusable prompt-launch dialog featuring horizontal zero-gap noun icon
// strips with trailing `+` add buttons for Profile, Project, and Directory (cwd),
// plus a live details area below for whichever icon currently holds cursor focus.
type Launch struct {
	title           string
	subtitle        string
	allowPromptEdit bool
	promptRequired  bool
	profileID       string
	projectID       string
	projectCleared  bool
	cwd             string
	presetCwd       string
	cwdUserPicked   bool
	offLimits       map[string]string
	rowIdx          int
	profileCur      int
	projectCur      int
	cwdCur          int
	profileOnAdd    bool
	projectOnAdd    bool
	cwdOnAdd        bool
	editingPrompt   bool
	promptBuf       *textedit.Buffer
	givenPrompt     string // as it was when the dialog opened
	promptPreview   func(LaunchPreviewInput) string
	errMsg          string
	synced          bool
	lastVersion     int64
}

// LaunchSpec constructs a page.Spec for the prompt launch dialog.
func LaunchSpec(ask LaunchAsk) page.Spec {
	return page.Spec{
		New: func() page.Page {
			presetCwd := cleanLaunchPath(ask.Cwd)
			return &Launch{
				title:           cmp.Or(strings.TrimSpace(ask.Title), "Launch Prompt"),
				subtitle:        strings.TrimSpace(ask.Subtitle),
				allowPromptEdit: ask.AllowPromptEdit,
				promptRequired:  ask.PromptRequired,
				profileID:       strings.TrimSpace(ask.ProfileID),
				projectID:       strings.TrimSpace(ask.ProjectID),
				projectCleared:  ask.ProjectCleared && strings.TrimSpace(ask.ProjectID) == "",
				cwd:             presetCwd,
				presetCwd:       presetCwd,
				offLimits:       maps.Clone(ask.OffLimits),
				promptBuf:       textedit.New(ask.Prompt),
				givenPrompt:     ask.Prompt,
				promptPreview:   ask.PromptPreview,
			}
		},
		Keys: launchKeys(),
	}
}

func launchKeys() []page.Key {
	cmd := func(name string) page.Command { return page.Command{Name: name} }
	return []page.Key{
		{Name: "esc", Mode: "insert", Intent: cmd("stop_edit")},
		{Name: "enter", Mode: "insert", When: "pasting", Intent: cmd("newline")},
		{Name: "enter", Mode: "insert", When: "!pasting", Intent: cmd("save_edit")},
		{Name: "ctrl+s", Mode: "insert", Intent: cmd("save_and_confirm")},
		{Name: "esc", Mode: "normal", Intent: cmd("close")},
		{Name: "q", Mode: "normal", Intent: cmd("close")},
		{Name: "enter", Mode: "normal", Intent: cmd("activate")},
		{Name: "space", Mode: "normal", Intent: cmd("activate")},
		{Name: "ctrl+s", Mode: "normal", Intent: cmd("confirm")},
		{Name: "tab", Mode: "normal", Intent: cmd("next_row")},
		{Name: "backtab", Mode: "normal", Intent: cmd("prev_row")},
		{Name: "+", Mode: "normal", Intent: cmd("add_current")},
		{Name: "=", Mode: "normal", Intent: cmd("add_current")},
		{Name: "0", Mode: "normal", Intent: cmd("strip_first")},
		{Name: "^", Mode: "normal", Intent: cmd("strip_first")},
		{Name: "$", Mode: "normal", Intent: cmd("strip_last")},
		{Name: "backspace", Mode: "normal", Intent: cmd("clear_row")},
		{Name: "x", Mode: "normal", Intent: cmd("clear_row")},
		{Name: "i", Mode: "normal", Intent: cmd("edit_prompt")},
		{Name: "a", Mode: "normal", Intent: cmd("edit_prompt")},
	}
}

func (p *Launch) Title() string         { return p.title }
func (p *Launch) RowIndex() int         { return p.rowIdx }
func (p *Launch) ProfileID() string     { return p.profileID }
func (p *Launch) ProjectID() string     { return p.projectID }
func (p *Launch) Cwd() string           { return p.cwd }
func (p *Launch) PromptText() string    { return p.promptBuf.String() }
func (p *Launch) AllowPromptEdit() bool { return p.allowPromptEdit }
func (p *Launch) Editing() bool         { return p.editingPrompt }
func (p *Launch) ProfileCursor() int    { return p.profileCur }
func (p *Launch) ProjectCursor() int    { return p.projectCur }
func (p *Launch) CwdCursor() int        { return p.cwdCur }

func (p *Launch) PromptTextAroundCaret() (string, string) {
	runes := []rune(p.promptBuf.String())
	pos := max(0, min(p.promptBuf.Cursor(), len(runes)))
	return string(runes[:pos]), string(runes[pos:])
}

// FinalPrompt returns the exact final prompt that will be sent given the current
// dialog selection and typed prompt text. It is pure and never mutates Launch state.
func (p *Launch) FinalPrompt(s page.Snapshot) string {
	userText := p.promptBuf.String()
	if p.promptPreview == nil {
		return strings.TrimSpace(userText)
	}
	profID := p.profileID
	var harness, projTitle string
	if s != nil {
		if profID == "" {
			if profs := p.profiles(s); len(profs) > 0 {
				profID = profs[0].ID
			}
		}
		if profID != "" {
			if prof, ok := s.Record(domain.Ref{Kind: "profile", ID: profID}); ok {
				harness = strings.TrimSpace(prof.StringProp("harness"))
			}
		}
		if p.projectID != "" && !p.projectCleared {
			if proj, ok := s.Record(domain.Ref{Kind: "project", ID: p.projectID}); ok {
				projTitle = proj.Title()
			}
		}
	}
	return strings.TrimSpace(p.promptPreview(LaunchPreviewInput{
		ProfileID:      profID,
		Harness:        harness,
		ProjectID:      p.projectID,
		ProjectTitle:   projTitle,
		ProjectCleared: p.projectCleared,
		Cwd:            p.cwd,
		Prompt:         userText,
	}))
}

func (p *Launch) rowCount() int {
	if p.allowPromptEdit {
		return 4
	}
	return 3
}

func (p *Launch) Facts(s page.Snapshot) page.Facts {
	extra := map[string]string{"form": "true", "launch": "true"}
	if p.editingPrompt {
		extra["editing"] = "true"
	}
	f := page.Facts{
		Editing:  p.editingPrompt,
		EditText: p.promptBuf.String(),
		Caret:    p.promptBuf.Cursor(),
		TextLen:  p.promptBuf.Len(),
		Extra:    extra,
	}
	if !p.editingPrompt {
		n := p.rowCount()
		f.Cursor = page.Cursor{
			At:          clamp(p.rowIdx, n),
			Size:        n,
			Chrome:      10,
			RowHeight:   1,
			ViewTop:     0,
			ViewBottom:  n - 1,
			HasViewport: true,
		}
	}
	return f
}

func launchKeyFor(mode, cmdName string) string {
	for _, k := range launchKeys() {
		if k.Mode != mode {
			continue
		}
		if c, ok := k.Intent.(page.Command); ok && c.Name == cmdName {
			return k.Name
		}
	}
	return ""
}

func (p *Launch) Do(in page.Intent, s page.Snapshot) []page.Effect {
	p.ensureSynced(s)
	switch in := in.(type) {
	case page.Settle:
		p.promptBuf.SetWrapWidth(promptBoxWidth(in.W - 4))
		p.promptBuf.SetWrapMode(textedit.WrapInput)
		p.promptBuf.SetVisualLines(visualLinesEnabled(s))
	case page.Type:
		if p.editingPrompt {
			p.promptBuf.TypeRune(in.Rune)
		}
	case page.Edit:
		if p.editingPrompt {
			p.promptBuf.ApplyReadline(in.Op)
		}
	case page.Insert:
		if p.editingPrompt && p.allowPromptEdit {
			p.promptBuf.InsertText(in.Text)
			p.errMsg = ""
		}
	case page.ReplaceText:
		if p.allowPromptEdit {
			p.promptBuf.ReplaceBeforeCaret(in.Back, in.Text)
			p.errMsg = ""
		}
	case page.Select:
		if !p.editingPrompt {
			p.rowIdx = clamp(in.Index, p.rowCount())
			p.errMsg = ""
		}
	case page.Column:
		if !p.editingPrompt {
			p.stepStrip(in.Step, s)
		}
	case page.Click:
		return p.handleClick(in, s)
	case page.Update:
		return p.applyUpdate(in.Value, s)
	case page.Command:
		return p.command(in.Name, s)
	}
	return nil
}

func (p *Launch) handleClick(in page.Click, s page.Snapshot) []page.Effect {
	switch in.Kind {
	case "launch_profile":
		p.editingPrompt = false
		p.rowIdx = launchRowProfile
		profs := p.profiles(s)
		if in.Index >= len(profs) {
			p.profileCur = len(profs)
			p.profileOnAdd = true
			return []page.Effect{page.Result{Value: LaunchCreate{Kind: "profile", ProjectID: p.projectID}}}
		}
		p.profileCur = clamp(in.Index, len(profs))
		p.profileOnAdd = false
		p.profileID = profs[p.profileCur].ID
		p.errMsg = ""
	case "launch_project":
		p.editingPrompt = false
		p.rowIdx = launchRowProject
		projs := p.projects(s)
		if in.Index >= len(projs) {
			p.projectCur = len(projs)
			p.projectOnAdd = true
			return []page.Effect{page.Result{Value: LaunchCreate{Kind: "project", ProjectID: p.projectID}}}
		}
		p.projectCur = clamp(in.Index, len(projs))
		p.projectOnAdd = false
		p.selectProject(projs[p.projectCur].ID, s)
	case "launch_cwd":
		p.editingPrompt = false
		p.rowIdx = launchRowCwd
		cwds := p.cwds(s)
		if in.Index >= len(cwds) {
			p.cwdCur = len(cwds)
			p.cwdOnAdd = true
			return []page.Effect{page.Result{Value: LaunchCreate{Kind: "dir", ProjectID: p.projectID}}}
		}
		p.cwdCur = clamp(in.Index, len(cwds))
		p.cwdOnAdd = false
		p.cwd = cwds[p.cwdCur].Path
		p.cwdUserPicked = true
		p.errMsg = ""
	case "launch_prompt":
		if p.allowPromptEdit {
			p.rowIdx = launchRowPrompt
			p.editingPrompt = true
		}
	case "launch_confirm":
		return p.confirm(s)
	}
	return nil
}

func (p *Launch) applyUpdate(val any, s page.Snapshot) []page.Effect {
	switch cmd := val.(type) {
	case LaunchErr:
		p.errMsg = cmd.Msg
	case LaunchSelect:
		v := strings.TrimSpace(cmd.Value)
		p.errMsg = ""
		switch cmd.Kind {
		case "profile":
			p.profileID = v
			p.rowIdx = launchRowProfile
			p.syncProfileCursor(s)
		case "project":
			p.rowIdx = launchRowProject
			p.selectProject(v, s)
			p.syncProjectCursor(s)
		case "dir":
			clean := cleanLaunchPath(v)
			p.presetCwd = clean
			p.cwd = clean
			p.cwdUserPicked = true
			p.rowIdx = launchRowCwd
			p.syncCwdCursor(s)
		}
	}
	return nil
}

func (p *Launch) command(name string, s page.Snapshot) []page.Effect {
	switch name {
	case "stop_edit":
		p.editingPrompt = false
	case "newline":
		p.promptBuf.InsertText("\n")
	case "save_edit":
		p.editingPrompt = false
	case "save_and_confirm":
		p.editingPrompt = false
		return p.confirm(s)
	case "close":
		return []page.Effect{page.Close{}, page.Result{Value: LaunchCancelled{}}}
	case "next_row":
		p.rowIdx = (p.rowIdx + 1) % p.rowCount()
		p.errMsg = ""
	case "prev_row":
		n := p.rowCount()
		p.rowIdx = (p.rowIdx - 1 + n) % n
		p.errMsg = ""
	case "strip_first":
		p.jumpStrip(true, s)
	case "strip_last":
		p.jumpStrip(false, s)
	case "add_current":
		return p.triggerCreateForCurrentRow(s)
	case "clear_row":
		if p.rowIdx == launchRowProject {
			p.selectProject("", s)
			p.projectCleared = true
		} else if p.rowIdx == launchRowCwd {
			p.cwd = ""
			p.cwdUserPicked = false
			p.syncCwdCursor(s)
		}
	case "edit_prompt":
		if p.allowPromptEdit {
			p.rowIdx = launchRowPrompt
			p.editingPrompt = true
		}
	case "confirm":
		return p.confirm(s)
	case "activate":
		return p.activate(s)
	}
	return nil
}

func (p *Launch) activate(s page.Snapshot) []page.Effect {
	switch p.rowIdx {
	case launchRowProfile:
		if p.profileCur >= len(p.profiles(s)) {
			return []page.Effect{page.Result{Value: LaunchCreate{Kind: "profile", ProjectID: p.projectID}}}
		}
	case launchRowProject:
		projs := p.projects(s)
		if p.projectCur >= len(projs) {
			return []page.Effect{page.Result{Value: LaunchCreate{Kind: "project", ProjectID: p.projectID}}}
		}
		if !p.projectCleared && p.projectCur >= 0 && p.projectCur < len(projs) && p.projectID != projs[p.projectCur].ID {
			p.selectProject(projs[p.projectCur].ID, s)
		}
	case launchRowCwd:
		cwds := p.cwds(s)
		if p.cwdCur >= len(cwds) {
			return []page.Effect{page.Result{Value: LaunchCreate{Kind: "dir", ProjectID: p.projectID}}}
		}
		if p.cwdCur >= 0 && p.cwdCur < len(cwds) {
			p.cwd = cwds[p.cwdCur].Path
			p.cwdUserPicked = true
		}
	case launchRowPrompt:
		if p.allowPromptEdit {
			p.editingPrompt = true
			return nil
		}
	}
	return p.confirm(s)
}

func (p *Launch) triggerCreateForCurrentRow(s page.Snapshot) []page.Effect {
	switch p.rowIdx {
	case launchRowProfile:
		p.profileCur = len(p.profiles(s))
		p.profileOnAdd = true
		return []page.Effect{page.Result{Value: LaunchCreate{Kind: "profile", ProjectID: p.projectID}}}
	case launchRowProject:
		p.projectCur = len(p.projects(s))
		p.projectOnAdd = true
		return []page.Effect{page.Result{Value: LaunchCreate{Kind: "project", ProjectID: p.projectID}}}
	case launchRowCwd:
		p.cwdCur = len(p.cwds(s))
		p.cwdOnAdd = true
		return []page.Effect{page.Result{Value: LaunchCreate{Kind: "dir", ProjectID: p.projectID}}}
	}
	return nil
}

func (p *Launch) confirm(s page.Snapshot) []page.Effect {
	if reason := strings.TrimSpace(p.offLimits[p.profileID]); reason != "" {
		p.errMsg = reason
		return []page.Effect{page.Status{Text: reason, IsErr: true}}
	}
	if p.promptRequired && strings.TrimSpace(p.promptBuf.String()) == "" {
		p.rowIdx = launchRowPrompt
		p.errMsg = "Type a prompt before sending (i to type, esc to cancel)"
		return []page.Effect{page.Status{Text: p.errMsg, IsErr: true}}
	}
	if p.profileID == "" {
		if profs := p.profiles(s); len(profs) > 0 {
			p.profileID = profs[0].ID
		}
	}
	if p.cwd == "" {
		if cwds := p.cwds(s); len(cwds) > 0 {
			p.cwd = cwds[0].Path
		}
	}
	p.errMsg = ""
	return []page.Effect{
		page.Status{Text: "", IsErr: false},
		page.Result{Value: LaunchConfirmed{
			ProfileID:      p.profileID,
			ProjectID:      p.projectID,
			ProjectCleared: p.projectCleared,
			Cwd:            p.cwd,
			Prompt:         p.promptBuf.String(),
		}},
	}
}

func (p *Launch) stepStrip(delta int, s page.Snapshot) {
	if delta == 0 {
		return
	}
	p.errMsg = ""
	switch p.rowIdx {
	case launchRowProfile:
		profs := p.profiles(s)
		total := len(profs) + 1 // trailing `+`
		p.profileCur = max(0, min(total-1, p.profileCur+delta))
		p.profileOnAdd = p.profileCur >= len(profs)
		if p.profileCur < len(profs) {
			p.profileID = profs[p.profileCur].ID
		}
	case launchRowProject:
		projs := p.projects(s)
		total := len(projs) + 1 // trailing `+`
		p.projectCur = max(0, min(total-1, p.projectCur+delta))
		p.projectOnAdd = p.projectCur >= len(projs)
		if p.projectCur < len(projs) {
			p.selectProject(projs[p.projectCur].ID, s)
		}
	case launchRowCwd:
		cwds := p.cwds(s)
		total := len(cwds) + 1 // trailing `+`
		p.cwdCur = max(0, min(total-1, p.cwdCur+delta))
		p.cwdOnAdd = p.cwdCur >= len(cwds)
		if p.cwdCur < len(cwds) {
			p.cwd = cwds[p.cwdCur].Path
			p.cwdUserPicked = true
		}
	}
}

func (p *Launch) jumpStrip(first bool, s page.Snapshot) {
	p.errMsg = ""
	switch p.rowIdx {
	case launchRowProfile:
		profs := p.profiles(s)
		if first {
			p.profileCur = 0
			p.profileOnAdd = false
			if len(profs) > 0 {
				p.profileID = profs[0].ID
			}
		} else {
			p.profileCur = len(profs) // `+`
			p.profileOnAdd = true
		}
	case launchRowProject:
		projs := p.projects(s)
		if first {
			p.projectCur = 0
			p.projectOnAdd = false
			if len(projs) > 0 {
				p.selectProject(projs[0].ID, s)
			}
		} else {
			p.projectCur = len(projs) // `+`
			p.projectOnAdd = true
		}
	case launchRowCwd:
		cwds := p.cwds(s)
		if first {
			p.cwdCur = 0
			p.cwdOnAdd = false
			if len(cwds) > 0 {
				p.cwd = cwds[0].Path
				p.cwdUserPicked = true
			}
		} else {
			p.cwdCur = len(cwds) // `+`
			p.cwdOnAdd = true
		}
	}
}

func (p *Launch) selectProject(projectID string, s page.Snapshot) {
	changed := p.projectID != projectID
	p.projectID = projectID
	p.projectCleared = false
	if changed {
		p.cwdUserPicked = false
		p.cwdOnAdd = false
		cwds := p.cwds(s)
		if len(cwds) > 0 {
			p.cwd = cwds[0].Path
			p.cwdCur = 0
		} else {
			p.cwd = ""
			p.cwdCur = 0
		}
	}
}

func (p *Launch) ensureSynced(s page.Snapshot) {
	if s == nil {
		return
	}
	ver := page.Version(s)
	if !p.synced {
		p.synced = true
		p.lastVersion = ver
		p.syncProfileCursor(s)
		p.syncProjectCursor(s)
		p.syncCwdCursor(s)
		return
	}
	if ver != p.lastVersion {
		p.lastVersion = ver
		p.clampCursors(s)
	}
}

func (p *Launch) syncProfileCursor(s page.Snapshot) {
	p.profileOnAdd = false
	profs := p.profiles(s)
	if len(profs) == 0 {
		p.profileCur = 0
		return
	}
	for i, rec := range profs {
		if rec.ID == p.profileID {
			p.profileCur = i
			return
		}
	}
	p.profileCur = 0
	p.profileID = profs[0].ID
}

func (p *Launch) syncProjectCursor(s page.Snapshot) {
	p.projectOnAdd = false
	projs := p.projects(s)
	if len(projs) == 0 {
		p.projectCur = 0
		return
	}
	if p.projectID != "" {
		for i, rec := range projs {
			if rec.ID == p.projectID {
				p.projectCur = i
				return
			}
		}
	}
	p.projectCur = 0
}

func (p *Launch) syncCwdCursor(s page.Snapshot) {
	p.cwdOnAdd = false
	cwds := p.cwds(s)
	if len(cwds) == 0 {
		p.cwdCur = 0
		return
	}
	if p.cwd != "" {
		for i, c := range cwds {
			if c.Path == p.cwd {
				p.cwdCur = i
				return
			}
		}
	}
	p.cwdCur = 0
	p.cwd = cwds[0].Path
}

func (p *Launch) clampCursors(s page.Snapshot) {
	profs := p.profiles(s)
	if p.profileOnAdd {
		p.profileCur = len(profs)
	} else {
		p.profileCur = max(0, min(len(profs), p.profileCur))
	}
	projs := p.projects(s)
	if p.projectOnAdd {
		p.projectCur = len(projs)
	} else {
		p.projectCur = max(0, min(len(projs), p.projectCur))
	}
	cwds := p.cwds(s)
	if p.cwdOnAdd {
		p.cwdCur = len(cwds)
	} else {
		p.cwdCur = max(0, min(len(cwds), p.cwdCur))
		if p.cwd == "" && len(cwds) > 0 {
			p.cwd = cwds[0].Path
			p.cwdCur = 0
		}
	}
}

func (p *Launch) profiles(s page.Snapshot) []domain.Record {
	if s == nil {
		return nil
	}
	var out []domain.Record
	for rec := range s.Records("profile") {
		if rec.BoolProp("archived") {
			continue
		}
		out = append(out, rec)
	}
	return out
}

func (p *Launch) projects(s page.Snapshot) []domain.Record {
	if s == nil {
		return nil
	}
	var out []domain.Record
	for rec := range s.Records("project") {
		if rec.BoolProp("archived") {
			continue
		}
		out = append(out, rec)
	}
	return out
}

func (p *Launch) cwds(s page.Snapshot) []domain.CwdCandidate {
	if s == nil {
		return nil
	}
	projects := p.projects(s)
	dirs := collectRecords(s, "dir")
	worktrees := collectRecords(s, "worktree")
	tasks := collectRecords(s, "task")
	panes := collectRecords(s, "pane")
	for live := range s.LivePanes() {
		panes = append(panes, live)
	}
	rels := s.Relations("")
	return domain.BuildCwdCandidates(p.projectID, projects, dirs, panes, worktrees, tasks, rels, p.presetCwd, p.cwd)
}

func collectRecords(s page.Snapshot, kind string) []domain.Record {
	var out []domain.Record
	for rec := range s.Records(kind) {
		out = append(out, rec)
	}
	return out
}

func cleanLaunchPath(raw string) string {
	s := strings.TrimSpace(domain.ResolveCwd(raw))
	if s == "" {
		return ""
	}
	return filepath.Clean(s)
}

func selectedIdx(ids []string, want string) int {
	if want == "" {
		return -1
	}
	return slices.Index(ids, want)
}
