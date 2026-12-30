package app

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/form"
)

var replayQuestionRe = regexp.MustCompile(`(?i)(should i|would you like|which (?:option|approach)|do you want|please confirm|approve\?|allow\?|continue\?|press enter to|\[y/n\]|\(y/n\))`)

// replayHost tracks live terminal submission and full-scrollback output capture for pageReplay.
type replayHost struct {
	paneID          string
	activeStep      int
	baselineLines   int
	lastStatus      string
	lastEpoch       uint64
	lastSubmittedAt time.Time
	sawRunning      bool
}

func newReplayHost() *replayHost {
	return &replayHost{activeStep: -1}
}

func (r *replayHost) pane() string { return r.paneID }

func (r *replayHost) setPane(id string) {
	r.paneID = id
	r.activeStep = -1
	r.baselineLines = 0
	r.lastStatus = ""
	r.lastEpoch = 0
	r.sawRunning = false
}

func (r *replayHost) beginStep(paneID string, stepIdx, baseline int) {
	r.paneID = paneID
	r.activeStep = stepIdx
	r.baselineLines = baseline
	r.lastStatus = "running"
	r.lastSubmittedAt = time.Now()
	r.sawRunning = false
}

func (r *replayHost) clearActive() {
	r.activeStep = -1
	r.sawRunning = false
}

func (r *replayHost) isTracking() (paneID string, stepIdx int, ok bool) {
	if r == nil || r.paneID == "" || r.activeStep < 0 {
		return "", -1, false
	}
	return r.paneID, r.activeStep, true
}

func (r *replayHost) baseline() int              { return r.baselineLines }
func (r *replayHost) submittedAt() time.Time     { return r.lastSubmittedAt }
func (r *replayHost) markSawRunning()            { r.sawRunning = true }
func (r *replayHost) hasSeenRunning() bool       { return r.sawRunning }
func (r *replayHost) lastObservedStatus() string { return r.lastStatus }
func (r *replayHost) lastObservedEpoch() uint64  { return r.lastEpoch }
func (r *replayHost) recordObserved(st string, ep uint64) {
	r.lastStatus = st
	r.lastEpoch = ep
}

// formatReplayPayload expands escape sequences (\n, \r, \t) in tmpl and substitutes %s with text.
// Returns the body to write and whether a final newline/enter submit should be sent.
func formatReplayPayload(text, tmpl string) (body string, submit bool) {
	if tmpl == "" {
		tmpl = "%s\n"
	}
	expanded := strings.NewReplacer(
		`\r\n`, "\n",
		`\n`, "\n",
		`\r`, "\r",
		`\t`, "\t",
	).Replace(tmpl)

	var full string
	if strings.Contains(expanded, "%s") {
		full = strings.ReplaceAll(expanded, "%s", text)
	} else {
		full = text + expanded
	}
	if strings.HasSuffix(full, "\n") {
		return strings.TrimSuffix(full, "\n"), true
	}
	if strings.HasSuffix(full, "\r") {
		return strings.TrimSuffix(full, "\r"), true
	}
	return full, false
}

func escapeReplayTemplateForForm(tmpl string) string {
	if tmpl == "" {
		return `%s\n`
	}
	return strings.NewReplacer(
		"\r\n", `\n`,
		"\n", `\n`,
		"\r", `\r`,
		"\t", `\t`,
	).Replace(tmpl)
}

func unescapeReplayTemplateFromForm(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return "%s\n"
	}
	return strings.NewReplacer(
		`\r\n`, "\n",
		`\n`, "\n",
		`\r`, "\r",
		`\t`, "\t",
	).Replace(raw)
}

func (a *App) replayHistoryLines(paneID string) []string {
	if a.mux == nil || paneID == "" {
		return nil
	}
	type historySnapper interface {
		SnapshotHistory(paneID string) (mux.PaneHistory, error)
	}
	if hs, ok := a.mux.(historySnapper); ok {
		if h, err := hs.SnapshotHistory(paneID); err == nil {
			return h.Lines
		}
	}
	if txt, err := a.mux.SnapshotText(paneID); err == nil && txt != "" {
		return strings.Split(txt, "\n")
	}
	return nil
}

func (a *App) captureReplayOutput(paneID string, baseline int) string {
	lines := a.replayHistoryLines(paneID)
	if len(lines) == 0 {
		return ""
	}
	start := baseline
	if start < 0 || start >= len(lines) {
		start = 0
	}
	// Trim trailing completely blank viewport padding rows while preserving all content lines.
	end := len(lines)
	for end > start && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	if end <= start {
		return ""
	}
	return strings.Join(lines[start:end], "\n")
}

func (a *App) handleReplaySubmit(e page.ReplaySubmit) {
	if a.mux == nil || e.Pane == "" {
		a.ui.setStatus("No live replay terminal connected (press o for Replay Setup)", true)
		return
	}
	if a.replay == nil {
		a.replay = newReplayHost()
	}
	baseline := len(a.replayHistoryLines(e.Pane))
	a.replay.beginStep(e.Pane, e.StepIdx, baseline)

	body, submit := formatReplayPayload(e.Text, e.Template)
	sending, err := a.dispatcher.SendToPane(a.ctxBG(), dispatch.PaneText{PaneID: e.Pane, Text: body, NoEnter: !submit})
	if err == nil && !sending.Sent {
		a.replay.clearActive()
		if sending.Message.ID != "" && sending.Message.StringProp("state") == domain.MessageApproved &&
			a.resolveUnsentTextMessages([]domain.Record{sending.Message}, "") {
			return
		}
		a.ui.setStatus("Step "+sending.Note(), true)
		return
	}
	if err != nil {
		a.replay.clearActive()
		a.ui.setStatus("Replay submit failed: "+err.Error(), true)
		return
	}
	taskID := ""
	if a.store != nil {
		if pRec, gerr := a.store.Get(context.Background(), domain.Ref{Kind: "pane", ID: e.Pane}); gerr == nil {
			taskID = strings.TrimSpace(pRec.StringProp("taskId"))
		}
	}
	if taskID == "" {
		if pRec, ok := a.ui.savedPaneByID(e.Pane); ok {
			taskID = strings.TrimSpace(pRec.StringProp("taskId"))
		}
	}
	if taskID == "" {
		if info, ok := a.mux.Get(e.Pane); ok {
			taskID = strings.TrimSpace(info.TaskID)
		}
	}
	a.scanUserPromptText(e.Pane, taskID, cmp.Or(strings.TrimSpace(e.Text), strings.TrimSpace(body)))
	a.ui.setStatus(fmt.Sprintf("Submitted step %d -> %s", e.StepIdx+1, e.Pane), false)
}

func (a *App) handleReplayCapture(e page.ReplayCapture) {
	if e.Pane == "" {
		a.ui.setStatus("No live replay terminal to capture", true)
		return
	}
	base := 0
	if a.replay != nil && a.replay.pane() == e.Pane {
		base = a.replay.baseline()
	}
	out := a.captureReplayOutput(e.Pane, base)
	a.tell(pageReplay, page.ReplayPaneEvent{
		Pane:          e.Pane,
		Status:        "idle",
		Output:        out,
		StepIdx:       e.StepIdx,
		ManualCapture: true,
	})
}

func (a *App) isReplayPaneAskingQuestion(paneID, captured string, info mux.PaneInfo) bool {
	if info.Status == "needs_input" {
		return true
	}
	// Check open agent-originated questions captured for this pane since submission.
	if a.store != nil && a.replay != nil {
		since := a.replay.submittedAt()
		for _, kind := range []string{"decision", "question"} {
			qs, _ := a.store.List(context.Background(), domain.Query{Kind: kind, Limit: 50})
			for _, q := range qs {
				if q.StringProp("paneId") == paneID &&
					domain.NeedsAnswer(q) &&
					!q.UpdatedAt.Before(since) {
					return true
				}
			}
		}
	}
	// Check tail lines of captured output for interactive question prompts.
	if captured != "" {
		lines := splitNonEmpty(captured)
		if len(lines) > 8 {
			lines = lines[len(lines)-8:]
		}
		for _, ln := range lines {
			if replayQuestionRe.MatchString(ln) {
				return true
			}
		}
	}
	return false
}

// pollReplayPane runs on the UI thread during renderAndFlush to observe live pane state
// changes, capture full scrollback output, and advance auto-play safely.
func (a *App) pollReplayPane() {
	if a.mux == nil || a.replay == nil {
		return
	}
	paneID, stepIdx, ok := a.replay.isTracking()
	if !ok {
		return
	}
	info, exists := a.livePane(paneID)
	if !exists {
		return
	}
	if info.Status == "running" {
		a.replay.markSawRunning()
		a.replay.recordObserved(info.Status, info.Epoch)
		return
	}
	// Avoid prematurely declaring a step finished before the PTY has had a moment to begin
	// processing the submitted input.
	elapsed := time.Since(a.replay.submittedAt())
	if info.Status == "idle" && !a.replay.hasSeenRunning() && elapsed < 1500*time.Millisecond {
		return
	}
	if info.Status == a.replay.lastObservedStatus() && info.Epoch == a.replay.lastObservedEpoch() && info.Status != "idle" && info.Status != "needs_input" && info.Status != "exited" {
		return
	}

	baseline := a.replay.baseline()
	if a.mux.IsRemote() {
		if a.replayReady != nil {
			return
		}
		// Only the UI loop consumes this one-shot completion. In particular,
		// autoplay may submit a new step, so do not apply it inside a frame.
		ready := make(chan func(), 1)
		a.replayReady = ready
		submitted := a.replay.submittedAt()
		go func() {
			captured := a.captureReplayOutput(paneID, baseline)
			ready <- func() {
				id, idx, active := a.replay.isTracking()
				if !active || id != paneID || idx != stepIdx || submitted != a.replay.submittedAt() {
					return
				}
				current, found := a.livePane(id)
				if !found || current.Status != info.Status || current.Epoch != info.Epoch {
					return
				}
				a.applyReplayOutput(paneID, stepIdx, info, captured)
			}
		}()
		return
	}
	a.applyReplayOutput(paneID, stepIdx, info, a.captureReplayOutput(paneID, baseline))
}

func (a *App) applyReplayOutput(paneID string, stepIdx int, info mux.PaneInfo, captured string) {
	asking := a.isReplayPaneAskingQuestion(paneID, captured, info)
	a.replay.recordObserved(info.Status, info.Epoch)
	if info.Status == "idle" || info.Status == "needs_input" || info.Status == "exited" || asking {
		a.replay.clearActive()
	}
	a.tell(pageReplay, page.ReplayPaneEvent{
		Pane:           paneID,
		Status:         info.Status,
		AskingQuestion: asking,
		Output:         captured,
		StepIdx:        stepIdx,
	})
}

func (a *App) replayTargetOptions() []string {
	opts := []string{"terminal"}
	seen := map[string]bool{"terminal": true, "shell": true}
	for _, h := range mux.SupportedHarnesses() {
		if h.ID == "" || seen[h.ID] {
			continue
		}
		seen[h.ID] = true
		opts = append(opts, h.ID)
	}
	if a.store != nil {
		if recs, err := a.store.List(context.Background(), domain.Query{Kind: "harness", Limit: 50}); err == nil {
			for _, r := range recs {
				id := strings.TrimSpace(r.ID)
				if id != "" && !seen[id] {
					seen[id] = true
					opts = append(opts, id)
				}
			}
		}
	}
	if a.mux != nil {
		for _, p := range a.mux.List() {
			if p.Status == "exited" {
				continue
			}
			opts = append(opts, "pane:"+p.ID)
		}
	}
	return opts
}

func discoverReplayFiles() []string {
	var dirs []string
	if wd, err := os.Getwd(); err == nil {
		dirs = append(dirs, wd, filepath.Join(wd, "docs"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs,
			filepath.Join(home, ".bright", "replays"),
			filepath.Join(home, "Downloads", "fml-patched", "docs"),
		)
	}
	seen := map[string]bool{}
	var out []string
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			name := strings.ToLower(e.Name())
			if strings.Contains(name, "replay") && strings.HasSuffix(name, ".json") {
				full := filepath.Join(dir, e.Name())
				if !seen[full] {
					seen[full] = true
					out = append(out, full)
				}
			}
		}
	}
	return out
}

// openReplaySetupDialog opens the 3-option Replay Setup / Load modal:
// 1. File (optional), 2. Target (terminal or agent harness), 3. Submit template (default %s\n).
func (a *App) openReplaySetupDialog(e page.ReplaySetup) {
	targetOpts := a.replayTargetOptions()
	curTarget := strings.TrimSpace(e.Target)
	if curTarget == "" {
		curTarget = "terminal"
	}
	curFile := strings.TrimSpace(e.File)
	if curFile == "" {
		if found := discoverReplayFiles(); len(found) > 0 {
			// Offer discovered file only as hint unless already set; keep optional!
			_ = found
		}
	}
	fields := []form.Field{
		{
			Name:  "file",
			Label: "File (optional)",
			Type:  domain.PropString,
			Value: curFile,
		},
		{
			Name:    "target",
			Label:   "Target (Terminal / Harness" + a.offLimitsAmong(targetOpts) + ")",
			Type:    domain.PropEnum,
			Options: targetOpts,
			Value:   curTarget,
		},
		{
			Name:  "template",
			Label: "Submit Template",
			Type:  domain.PropString,
			Value: escapeReplayTemplateForForm(cmp.Or(e.Template, "%s\n")),
		},
	}
	ask := form.Ask{
		Draft: true,
		Record: domain.Record{
			Kind:  "replay",
			ID:    "setup",
			Props: map[string]any{"title": "Replay Setup (Load · Target · Submit)"},
		},
		Fields:   fields,
		StartIdx: 0,
	}
	a.openFormDialog(ask, false, func(values map[string]any) {
		filePath := strings.TrimSpace(domain.FormatValue(values["file"]))
		target := strings.TrimSpace(domain.FormatValue(values["target"]))
		if target == "" {
			target = "terminal"
		}
		tmpl := unescapeReplayTemplateFromForm(domain.FormatValue(values["template"]))
		paneID, harness, err := a.ensureReplayPane(target)
		if err != nil {
			a.ui.setStatus("Replay target failed: "+err.Error(), true)
			return
		}
		if a.replay == nil {
			a.replay = newReplayHost()
		}
		a.replay.setPane(paneID)
		a.tell(pageReplay, page.ReplayConfigured{
			File:     filePath,
			Target:   target,
			Harness:  harness,
			PaneID:   paneID,
			Template: tmpl,
		})
	})
}

func (a *App) ensureReplayPane(target string) (paneID, harness string, err error) {
	if a.mux == nil {
		return "", "", fmt.Errorf("terminal multiplexer unavailable")
	}
	if strings.HasPrefix(target, "pane:") {
		id := strings.TrimPrefix(target, "pane:")
		if info, ok := a.mux.Get(id); ok {
			return info.ID, cmp.Or(info.Harness, "shell"), nil
		}
		return "", "", fmt.Errorf("pane %q is no longer running", id)
	}
	harnessID := target
	if harnessID == "terminal" || harnessID == "" {
		harnessID = "shell"
	}
	spec := mux.BuiltinHarness(harnessID)
	if a.store != nil {
		if rec, gerr := a.store.Get(context.Background(), domain.Ref{Kind: "harness", ID: harnessID}); gerr == nil {
			spec = mux.HarnessFromRecord(rec)
		}
	}
	wd, _ := os.Getwd()
	opts := mux.SpawnOptions{
		Title:   "replay · " + target,
		Harness: harnessID,
		Model:   spec.Model,
		Cwd:     wd,
		Cols:    120,
		Rows:    30,
	}
	if harnessID == "shell" {
		shell := cmp.Or(os.Getenv("SHELL"), "/bin/zsh")
		opts.Command = shell + " -l"
	} else {
		bin, args := spec.BuildCommand("", "")
		if len(args) > 0 {
			opts.Command = bin + " " + strings.Join(args, " ")
		} else {
			opts.Command = bin
		}
	}
	info, serr := a.mux.Spawn(opts)
	if serr != nil {
		return "", "", serr
	}
	if a.store != nil {
		_, _ = a.store.Upsert(context.Background(), "pane", info.ID, map[string]any{
			"title":     info.Title,
			"harness":   info.Harness,
			"model":     info.Model,
			"runStatus": info.Status,
			"command":   info.Command,
			"cwd":       info.Cwd,
		})
	}
	return info.ID, harnessID, nil
}

func (a *App) handleReplayEditStep(e page.ReplayEditStep) {
	title := fmt.Sprintf("Edit Replay Step %d", e.StepIdx+1)
	if strings.TrimSpace(e.Title) != "" {
		title = fmt.Sprintf("Edit Step %d · %s", e.StepIdx+1, truncateTitle(e.Title, 32))
	}
	a.openInputDialog(title, "Tweak your prompt text · Enter saves · Esc cancels", e.Prompt, func(text string) {
		a.tell(pageReplay, page.ReplayStepEdited{
			StepIdx: e.StepIdx,
			Prompt:  text,
		})
	})
}
