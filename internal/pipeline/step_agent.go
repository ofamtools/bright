package pipeline

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-agentkit/recover"
)

// StepSignalID returns the deterministic store record ID for a run+step completion signal.
func StepSignalID(runID, stepID string) string {
	return runID + ":" + stepID
}

func newStepToken() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// errAgain is what a person can ask for when an agent gave no answer.
var errAgain = errors.New("again")

// agentStep gives a step to an agent and waits until it is done.
func (e *Engine) agentStep(ctx context.Context, step StepSpec, pipeTitle string, handoff stepHandoff, baseEnv []string, advanceCh <-chan string, onProgress func(stepStatus, paneID, token, summary, output string)) (any, string, error) {
	m, paneID := handoff.manifest, ""
	if work := goesOn(ctx); work != nil {
		paneID = work.pane()
	}
	notes := func(stepStatus, pane, token, summary, output string) {
		paneID = cmp.Or(pane, paneID)
		if onProgress != nil {
			onProgress(stepStatus, pane, token, summary, output)
		}
	}
	var anew readAnew
	budget := recover.NewBudget(step.AutoFreshRetries, step.SilentAutoRetrySec)
	for {
		data, out, err := e.askAgent(ctx, step, pipeTitle, handoff, anew.asked(), budget, baseEnv, advanceCh, notes)
		if errors.Is(err, errAgain) || errors.As(err, new(*freshAsked)) {
			continue
		}
		if err == nil && e.store != nil {
			var again bool
			if again, err = anew.needed(ctx, e, step, m, data, out, paneID); again {
				if err = e.takeAnswerBack(ctx, m.RunID, step); err != nil {
					return nil, "", err
				}
				notes("running", "", "", step.Name+" is asked again, because something changed while it was reading", anew.asked())
				continue
			}
		}
		if !domain.IsOffLimits(err) && !left(ctx) { // else the step begins again, and still needs it
			e.forgetFresh(ctx, m.RunID, step.ID)
		}
		return data, out, err
	}
}

// askAgent asks one agent: in the pane that the step names while it is open, else in a new one. anew is
// why it is asked once more in the same step.
func (e *Engine) askAgent(ctx context.Context, step StepSpec, pipeTitle string, handoff stepHandoff, anew string, budget *recover.Budget, baseEnv []string, advanceCh <-chan string, onProgress progressFunc) (any, string, error) {
	m := handoff.manifest
	runID, pipelineID, taskID, cwd := m.RunID, m.PipelineID, m.TaskID, domain.ResolveCwd(m.Cwd)
	harness, model := e.whoDoes(ctx, step)
	stepToken := newStepToken()
	fresh := e.forFresh(ctx, runID, step.ID)
	if fresh != "" {
		step.PaneID = "" // the agent in that pane is the one that it was taken from
	}
	wait := agentWait{step: step, runID: runID, token: stepToken, harness: harness, strict: usesAnswers([]StepSpec{step}), budget: budget}
	openPane := ""
	if e.store != nil {
		var run domain.Record
		err := e.whenFree("the run of "+step.Name, func() (err error) {
			run, err = e.store.Get(ctx, domain.Ref{Kind: "run", ID: runID})
			return err
		})
		switch {
		case err == nil:
			steps := StepsOfRun(ctx, e.store, run)
			wait.strict = usesAnswers(steps)
			if openPane, err = e.openPane(ctx, runID, step, steps); err != nil {
				return nil, "", err
			}
		case !errors.Is(err, store.ErrNotFound): // without it nobody knows who may answer
			return nil, "", err
		}
	}
	if w, ok := e.takeOver(ctx, wait); ok && !goesOn(ctx).leaves() {
		return e.untilItEnds(ctx, w, advanceCh, onProgress)
	} else if ok { // a fresh one was asked for before the restart
		if err := e.letGo(ctx, w, onProgress); err != nil {
			return nil, "", err
		}
		fresh = e.forFresh(ctx, runID, step.ID)
	}
	var now workNow
	if e.store != nil && (asksToSay(step) || step.Remember != "") {
		var err error
		if _, now, err = e.noteBegin(ctx, step, m); err != nil {
			return nil, "", err
		}
		wait.commit = now.about()
	}
	prompt := step.Prompt
	if handoff.reason != "" {
		prompt += "\n\nWhy the work comes to this step now:\n" + handoff.reason
	}
	if handoff.reason == "" { // else they are in it
		prompt += e.handoffs(ctx, runID)
	}
	if fresh != "" {
		prompt += "\n\n" + fresh
	}
	if anew != "" {
		prompt += "\n\n" + anew
	} else if look := e.lastLook(ctx, step, cwd, now.head()); look != "" {
		prompt += "\n\n" + look
	}
	if len(step.Answers) > 0 && now.inGit() && now.about() == "" {
		prompt += "\n\nThere are changes here that are in no commit (git status shows them). Your answer is about the files as they are now, and about no commit."
	}
	if m.ProjectID != "" {
		prompt = fmt.Sprintf("Project: %s (`%s`) — run `mabu project context --id %s` (or MCP `project.context`) to fetch important saved project context.\n\n%s",
			m.ProjectTitle, m.ProjectID, m.ProjectID, prompt)
	}
	if handoff.stepIndex == 0 && m.WorktreePath == "" {
		prompt += "\n\nGit Worktree Policy: If this pipeline changes code in a git repo, create an isolated git worktree first and register it with Mabuchii before you change anything in it:\n" +
			"  git fetch origin; git worktree add --no-track -b <branch> <worktree-path> origin/<main branch>\n" +
			"  (start at HEAD instead when the checkout has commits that origin does not have and the work needs them, or when there is no origin)\n" +
			"  mabu worktree register --path <worktree-path> --branch <branch>\n" +
			"(auto-reads $MABUCHII_RUN_ID and $MABUCHII_TASK_ID; all downstream stages will run inside that worktree and attach their artifacts to it)."
	}
	if block := FormatHandoffPrompt(handoff.manifest, handoff.manifestPath, handoff.stepIndex); block != "" {
		prompt += "\n\n" + block
	}
	how := fmt.Sprintf(
		"\n\nStage identity env vars are set: MABUCHII_RUN_ID=%s MABUCHII_STEP_ID=%s MABUCHII_STEP_TOKEN=%s MABUCHII_ARTIFACTS_DIR=%s (plus MABUCHII_PANE_ID, MABUCHII_TASK_ID, MABUCHII_MANIFEST).\n"+
			"When this stage is complete, report completion + any created file paths via CLI:\n"+
			"  mabu pipeline complete_step --summary \"<summary>\" --artifacts \"<path1>,<path2>\"\n"+
			"(or report files mid-stage with `mabu pipeline report_artifact --path <file>`).",
		runID, step.ID, stepToken, m.ArtifactsDir,
	)
	if openPane != "" || asksToSay(step) {
		how = howToEnd(step, m, stepToken, openPane)
	}
	prompt, err := shortEnough(prompt, filepath.Join(m.ArtifactsDir, "prompt-"+slugify(step.ID)+"-"+stepToken+".md"))
	if err != nil {
		return nil, "", err
	}
	prompt += how

	if e.mux == nil {
		if wait.strict {
			return nil, "", errors.New("no agent can be asked here: this needs Mabuchii with its panes")
		}
		msg := "agent step queued (headless): " + prompt
		return msg, msg, nil
	}
	if openPane != "" {
		wait.paneID, wait.guest = openPane, true
		message, err := e.sendToPane(ctx, openPane, prompt)
		if err != nil {
			return nil, "", err
		}
		if message != "" {
			defer e.takeBack(ctx, message)
		}
		e.hears(advanceCh)
		if onProgress != nil {
			onProgress("running", openPane, stepToken, fmt.Sprintf("Sent to the open pane %s, as soon as its agent is free", openPane), "Sent to pane "+openPane)
		}
		return e.untilItEnds(ctx, wait, advanceCh, onProgress)
	}
	env := append(append([]string(nil), baseEnv...), domain.DualEnv("STEP_TOKEN", stepToken)...)
	var hSpec *mux.HarnessSpec
	if e.store != nil {
		if rec, herr := e.store.Get(ctx, domain.Ref{Kind: "harness", ID: harness}); herr == nil {
			hs := mux.HarnessFromRecord(rec)
			hSpec = &hs
		}
	}
	initialPrompt := prompt
	if strings.EqualFold(harness, "shell") {
		// Agent stages launched with the interactive shell harness (e.g. manual/test
		// stages) carry a Markdown briefing rather than an executable shell command.
		initialPrompt = ""
	}
	if e.store != nil && initialPrompt != "" {
		if rec, serr := e.store.Get(ctx, domain.Ref{Kind: "setting", ID: domain.PromptStripPhrasesSetting}); serr == nil {
			initialPrompt = domain.StripPromptPhrases(initialPrompt, domain.ParsePromptStripPhrases(rec.StringProp("value")))
		}
	}
	info, err := e.mux.Spawn(mux.SpawnOptions{
		Title:         fmt.Sprintf("%s · %s", pipeTitle, step.Name),
		Harness:       harness,
		HarnessSpec:   hSpec,
		Model:         model,
		Cwd:           cwd,
		TaskID:        taskID,
		ProjectID:     m.ProjectID,
		InitialPrompt: initialPrompt,
		Env:           env,
	})
	if err != nil {
		return nil, "", err
	}
	paneProps := map[string]any{
		"title":      info.Title,
		"harness":    info.Harness,
		"model":      info.Model,
		"runStatus":  info.Status,
		"command":    info.Command,
		"cwd":        info.Cwd,
		"taskId":     taskID,
		"pipelineId": pipelineID,
		"runId":      runID,
		"stepId":     step.ID,
	}
	if m.WorktreeID != "" {
		paneProps["worktreeId"] = m.WorktreeID
	}
	if m.RepoID != "" {
		paneProps["repoId"] = m.RepoID
	}
	_, _ = e.store.Upsert(ctx, "pane", info.ID, paneProps)
	if taskID != "" {
		_, _ = e.store.Relate(ctx, domain.Ref{Kind: "pane", ID: info.ID}, "works_on", domain.Ref{Kind: "task", ID: taskID}, nil)
	}
	e.hears(advanceCh)
	if onProgress != nil {
		onProgress("running", info.ID, stepToken, fmt.Sprintf("Running %s in %s — waiting for MCP pipeline.complete_step (v pane · a advance · x cancel)", harness, info.ID), fmt.Sprintf("Spawned %s pane %s (run=%s step=%s)...", harness, info.ID, runID, step.ID))
	}
	wait.paneID = info.ID
	return e.untilItEnds(ctx, wait, advanceCh, onProgress)
}

// untilItEnds waits for the agent that has a step, and shuts it down after that if the step wants it.
func (e *Engine) untilItEnds(ctx context.Context, w agentWait, advanceCh <-chan string, onProgress func(stepStatus, paneID, token, summary, output string)) (any, string, error) {
	var data any
	var out string
	var err error
	for asked := (*freshAsked)(nil); ; {
		e.hears(advanceCh)
		data, out, err = e.waitForAgentStep(ctx, w, advanceCh, onProgress)
		e.deaf(advanceCh)
		if !errors.As(err, &asked) {
			break
		}
		kept, werr := e.makeRoom(ctx, w, asked, onProgress)
		if kept == "" {
			return data, out, cmp.Or(werr, err)
		}
		w.kept, w.before = " · "+kept, true
	}
	if w.step.WhenDone == domain.WhenDoneStop && !w.guest && ctx.Err() == nil {
		if kept := e.shutDown(ctx, w, onProgress); kept != "" {
			out += "\n\n" + kept
		}
	}
	return data, out, err
}

// whoDoes is the program and the model for a step. An empty model is the choice of the program.
func (e *Engine) whoDoes(ctx context.Context, step StepSpec) (harness, model string) {
	if harness = step.Harness; harness == "" {
		harness = e.store.DefaultHarness(ctx)
	}
	return harness, step.Model
}

// lastWords is how long an agent has, after it said how its step ended, to end its turn.
const lastWords = 30 * time.Second

// shutDown stops the agent of a step that has ended, when its turn is over. What it wrote stays
// readable. It returns why the agent is still there, if somebody typed into its pane.
func (e *Engine) shutDown(ctx context.Context, w agentWait, onProgress func(stepStatus, paneID, token, summary, output string)) string {
	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()
	limit := time.After(lastWords)
	for told := false; ; {
		info, ok := e.mux.Get(w.paneID)
		if !ok || !info.Alive {
			return ""
		}
		if info.Typed {
			return "The agent in " + w.paneID + " was not shut down, because somebody typed into its pane."
		}
		if info.Status != "running" {
			break
		}
		if !told && onProgress != nil {
			onProgress("running", w.paneID, w.token, w.paneID+" has said how the step ended, and is shut down when its turn is over", "")
			told = true
		}
		select {
		case <-ticker.C:
			continue
		case <-limit:
		case <-ctx.Done():
			if left(ctx) {
				return ""
			}
		}
		break
	}
	if err := e.mux.Stop(w.paneID); err != nil {
		return "The agent in " + w.paneID + " could not be shut down: " + err.Error()
	}
	return ""
}

// openPane is the pane that a step names, if it is open and the step may go to its agent.
func (e *Engine) openPane(ctx context.Context, runID string, step StepSpec, steps []StepSpec) (string, error) {
	if step.PaneID == "" || e.mux == nil {
		return "", nil
	}
	if did, err := panesOf(ctx, e.store, runID, steps, step.NotBy); err != nil || did[step.PaneID] {
		return "", err
	}
	if info, ok := e.mux.Get(step.PaneID); !ok || !info.Alive {
		return "", nil
	}
	return step.PaneID, nil
}

// sendToPane sends a text the way every text goes to an agent: when it is free, and visible as a
// message until then. It returns the ID of that message, if it still waits.
func (e *Engine) sendToPane(ctx context.Context, paneID, text string) (message string, err error) {
	e.mu.Lock()
	invoke := e.invoker
	e.mu.Unlock()
	if invoke == nil {
		return "", errors.New("no action invoker wired to send to a pane")
	}
	sent, err := invoke(domain.WithOrigin(ctx, "Pipeline"), "pane.send", map[string]any{"id": paneID, "text": text})
	if err != nil {
		return "", fmt.Errorf("send to pane %s: %w", paneID, err)
	}
	if rec, ok := sent.(domain.Record); ok && rec.Kind == "message" {
		return rec.ID, nil
	}
	return "", nil
}

// takeBack drops a message that did not go out before its step ended. When Mabuchii stops it stays.
func (e *Engine) takeBack(ctx context.Context, message string) {
	if left(ctx) {
		return
	}
	ctx = context.WithoutCancel(ctx)
	rec, err := e.store.Get(ctx, domain.Ref{Kind: "message", ID: message})
	if err != nil || rec.StringProp("state") != domain.MessageWaiting && rec.StringProp("state") != domain.MessageApproved {
		return
	}
	e.mu.Lock()
	invoke := e.invoker
	e.mu.Unlock()
	_, _ = invoke(domain.WithOrigin(ctx, "Pipeline"), "message.drop", map[string]any{"id": message})
}

// handoffPart is what the command of a step needs besides, when the step asks for a handoff.
func handoffPart(step StepSpec) string {
	if !step.Handoff {
		return ""
	}
	return " --handoff \"<file or text for the next agent: what was done, what is open, what to look at>\""
}

// howToEnd tells an agent how to end a step. A pane that was open before has other values in its
// environment, or none, so there every value is in the command.
func howToEnd(step StepSpec, m RunManifest, token, openPane string) string {
	command := "mabu pipeline complete_step"
	if openPane != "" {
		command += fmt.Sprintf(" --runId %q --stepId %q --paneId %q --token %s", m.RunID, step.ID, openPane, token)
	}
	handoff := handoffPart(step)
	if len(step.Answers) == 0 {
		return "\n\nWhen this is done, say so with this command. Nothing else ends the step:\n  " + command + handoff + " --summary \"<summary>\" --artifacts \"<path1>,<path2>\""
	}
	text := "\n\nThis step ends only with one of these answers. To write it here, or to close the pane, does not count:"
	for _, name := range slices.Sorted(maps.Keys(step.Answers)) {
		text += fmt.Sprintf("\n  %s --answer %q", command, name)
		if step.Answers[name].NeedsReason {
			text += " --reason \"<file or text that says why>\""
		}
		text += handoff
	}
	return text + "\n--reason and --summary can be added to each. Save files for this in " + m.ArtifactsDir + ", not in the repo."
}

// agentWait is a step that an agent has, and in which pane.
type agentWait struct {
	step                          StepSpec
	runID, paneID, token, harness string
	commit                        string          // that the answer is about
	strict                        bool            // it ends only when somebody says so, not when the pane closes
	guest                         bool            // the pane was open before, and stays open
	before                        bool            // the agent was at work already before this wait
	kept                          string          // why it still has the step, when somebody wanted it to go
	budget                        *recover.Budget // automatic fresh-agent retry budget
}

// signalled is what the agent said with complete_step, if that ends the step.
func signalled(w agentWait, sig domain.Record) (said stepSaid, ok bool) {
	handoff := sig.StringProp("handoff")
	if w.step.Handoff && handoff == "" {
		return said, false
	}
	if len(w.step.Answers) == 0 {
		return stepSaid{Commit: w.commit, Handoff: handoff}, !w.strict || sig.StringProp("token") == w.token
	}
	name, named := answerNamed(w.step, sig.StringProp("answer"))
	said = stepSaid{Answer: name, Reason: sig.StringProp("reason"), Commit: w.commit, Handoff: handoff}
	return said, named && sig.StringProp("token") == w.token && (said.Reason != "" || !w.step.Answers[name].NeedsReason)
}

// outputEvery is how often the output of a waiting step is saved while it changes.
const outputEvery = 3 * time.Second

// waitForAgentStep waits for pipeline.complete_step, clean exit, manual advance, or cancellation.
func (e *Engine) waitForAgentStep(ctx context.Context, w agentWait, advanceCh <-chan string, onProgress func(stepStatus, paneID, token, summary, output string)) (any, string, error) {
	runID, stepID, paneID, stepToken, harness := w.runID, w.step.ID, w.paneID, w.token, w.harness
	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()
	lastReport, lastSummary, kept := time.Time{}, "", w.kept // kept is why "again" was not done
	var silent silence
	w.budget.ResetSilence()
	sawWorking, gone := w.before, false
	signalRef := domain.Ref{Kind: "step_signal", ID: StepSignalID(runID, stepID)}

	freshWord, done := e.hearsOfFresh(runID, stepID)
	defer done()
	e.planCheckIns(ctx, runID, stepID, paneID, stepToken)

	// Fast wakeup channel triggered by in-process store events for step_signal.
	sigWake := make(chan struct{}, 1)
	var unsub func()
	if e.store != nil {
		unsub = e.store.Subscribe(func(ev domain.Event) {
			if ev.Ref.Kind == "step_signal" && ev.Ref.ID == signalRef.ID {
				select {
				case sigWake <- struct{}{}:
				default:
				}
			}
		})
		defer unsub()
	}

	checkSignal := func() (done bool, data any, out string, err error) {
		if e.store == nil {
			return false, nil, "", nil
		}
		sig, getErr := e.store.Get(ctx, signalRef)
		if getErr != nil {
			return false, nil, "", nil
		}
		// Verify token & pane identity when present so stale/wrong signals never match.
		if tok := sig.StringProp("token"); tok != "" && stepToken != "" && tok != stepToken {
			return false, nil, "", nil
		}
		if pid := sig.StringProp("paneId"); pid != "" && pid != paneID {
			return false, nil, "", nil
		}
		said, ends := signalled(w, sig)
		if !ends {
			return false, nil, "", nil
		}
		summary := strings.TrimSpace(sig.StringProp("summary"))
		if said.Answer != "" {
			return true, said.fields(), said.text(summary), nil
		}
		if summary == "" {
			snap, _ := e.mux.SnapshotText(paneID)
			summary = lastNonEmptyLines(snap, 8)
		}
		if strings.EqualFold(sig.StringProp("status"), "failed") {
			if summary == "" {
				summary = fmt.Sprintf("%s reported step %s failed via MCP", harness, stepID)
			}
			return true, summary, joined(summary, said.Handoff), fmt.Errorf("%s failed: %s", stepID, summary)
		}
		if summary == "" {
			summary = fmt.Sprintf("Completed %s (%s) via pipeline.complete_step", harness, paneID)
		}
		if said.Handoff != "" {
			said.Answer = saidPassed
			return true, said.fields(), summary + "\n\n" + said.Handoff, nil
		}
		return true, summary, summary, nil
	}

	for {
		select {
		case <-ctx.Done():
			out := fmt.Sprintf("Cancelled %s pane %s", harness, paneID)
			if left(ctx) || w.guest {
				return out, out, ctx.Err()
			}
			if e.typedInto(paneID) {
				stays := paneStays{"The agent in " + paneID + " was not stopped, because somebody typed into its pane"}
				return stays, stays.words(), ctx.Err()
			}
			_ = e.mux.Stop(paneID)
			return out, out, ctx.Err()

		case note := <-advanceCh:
			snap, _ := e.mux.SnapshotText(paneID)
			tail := lastNonEmptyLines(snap, 8)
			if _, named := answerNamed(w.step, note); w.strict && !named && strings.EqualFold(strings.TrimSpace(note), errAgain.Error()) {
				why := ""
				if !w.guest {
					why = e.endsForNext(ctx, w, onProgress)
				}
				if ctx.Err() != nil {
					continue
				}
				if why == "" {
					return nil, "", errAgain
				}
				kept, lastSummary = " · "+why, ""
				if gone || onProgress == nil {
					continue
				}
				onProgress("needs_input", paneID, stepToken, why, "")
				continue
			}
			if len(w.step.Answers) > 0 {
				said, ok := personSays(w.step, note)
				if !ok {
					continue // the summary says which answers there are
				}
				said.Commit = w.commit
				return said.fields(), said.text(""), nil
			}
			if w.step.Handoff {
				said := stepSaid{Answer: saidPassed, Commit: w.commit, Handoff: strings.TrimSpace(note), Person: true}
				return said.fields(), said.text(tail), nil
			}
			if strings.TrimSpace(note) != "" {
				return note + "\n" + tail, note + "\n" + tail, nil
			}
			if tail == "" {
				tail = fmt.Sprintf("Completed %s (%s) — advanced", harness, paneID)
			}
			return tail, tail, nil

		case note := <-freshWord:
			if done, data, out, err := checkSignal(); done { // it was faster
				return data, out, err
			}
			return nil, "", &freshAsked{note}

		case <-sigWake:
			if done, data, out, err := checkSignal(); done {
				return data, out, err
			}

		case <-ticker.C:
			// 1. Primary deterministic completion path: cross-process SQLite WAL `step_signal`
			// written by MCP `pipeline.complete_step` or `mabu pipeline complete_step`.
			if done, data, out, err := checkSignal(); done {
				return data, out, err
			}

			info, ok := e.mux.Get(paneID)
			if w.strict && (!ok || !info.Alive) {
				if note, retry := w.budget.OnPaneGone(w.harness, paneID); retry {
					return e.triggerAutoFresh(onProgress, paneID, stepToken, note)
				}
				if !gone && onProgress != nil {
					onProgress("needs_input", paneID, stepToken, goneSummary(w), "")
				}
				gone = true
				continue
			}
			if !ok {
				out := fmt.Sprintf("Pane %s closed", paneID)
				return out, out, nil
			}
			snap, _ := e.mux.SnapshotText(paneID)
			tail := lastNonEmptyLines(snap, 6)

			if !info.Alive {
				if info.ExitCode != 0 {
					return tail, tail, fmt.Errorf("%s pane %s exited with code %d", harness, paneID, info.ExitCode)
				}
				if tail == "" {
					tail = fmt.Sprintf("%s pane %s completed (exit 0)", harness, paneID)
				}
				return tail, tail, nil
			}

			asks := e.asksPerson(info)
			if info.Status == "running" || asks {
				sawWorking = true
				silent.ended()
			} else if info.Status == "idle" && sawWorking {
				silent.goesOn(time.Now())
				silent.look(time.Now(), func() bool { return e.backgroundRuns(ctx, paneID) })
			}
			if w.strict {
				if note, retry := w.budget.OnTick(time.Now(), info.Status == "running" || asks, silent.atWork(), info.Typed || w.guest, func() bool { return e.backgroundRuns(ctx, paneID) }, w.harness, paneID); retry {
					return e.triggerAutoFresh(onProgress, paneID, stepToken, note)
				}
			}

			if onProgress != nil {
				summary := fmt.Sprintf("Running %s in %s — awaiting pipeline.complete_step (v pane · a advance · x cancel)", harness, paneID)
				stepSt := "running"
				if info.Status == "needs_input" {
					stepSt = "needs_input"
					summary = fmt.Sprintf("%s (%s) waiting for input — press v to open pane", harness, paneID)
				} else if silent.callsOwner(time.Now()) {
					stepSt = "needs_input"
					summary = fmt.Sprintf("%s (%s) is idle — press a to advance or v to inspect", harness, paneID)
				}
				if asks {
					summary = harness + " is waiting for your answer in its pane"
				} else if stepSt == "running" && silent.atWork() {
					summary = harness + " waits for its background work, which still runs"
				} else if len(w.step.Answers) > 0 {
					summary = waitSummary(w, stepSt)
				}
				summary += kept
				// Each summary goes with one status, so a new status is reported at once.
				if summary == lastSummary && time.Since(lastReport) < outputEvery {
					continue
				}
				lastReport, lastSummary = time.Now(), summary
				outText := tail
				if outText == "" {
					outText = fmt.Sprintf("Running %s in %s...", harness, paneID)
				}
				onProgress(stepSt, paneID, stepToken, summary, outText)
			}
		}
	}
}

// asksPerson reports whether the program of an agent shows a question that takes the keys. An agent
// whose last sentence is a question has stopped, and is not meant.
func (e *Engine) asksPerson(info mux.PaneInfo) bool {
	if info.Status != "needs_input" {
		return false
	}
	knows, ok := e.mux.(interface{ Asking(paneID string) bool })
	return !ok || knows.Asking(info.ID)
}

// goneSummary says that the pane closed and nothing was said.
func goneSummary(w agentWait) string {
	yes := "a goes on anyway"
	if len(w.step.Answers) > 0 {
		yes = howPersonAnswers(w.step)
	}
	return fmt.Sprintf("The pane of %s closed and nothing was said, so the step waits for you: the note \"again\" asks once more · %s · x stops the run", w.harness, yes)
}

func waitSummary(w agentWait, status string) string {
	if status == "running" {
		return fmt.Sprintf("%s works in %s, and has to say one of: %s", w.harness, w.paneID, answerNames(w.step))
	}
	return fmt.Sprintf("%s (%s) stopped without an answer: v shows the pane · the note \"again\" asks once more · %s", w.harness, w.paneID, howPersonAnswers(w.step))
}

func (e *Engine) triggerAutoFresh(onProgress func(stepStatus, paneID, token, summary, output string), paneID, token, note string) (any, string, error) {
	if onProgress != nil {
		onProgress("running", paneID, token, note, note)
	}
	return nil, "", &freshAsked{note}
}

func lastNonEmptyLines(text string, maxLines int) string { return recover.LastLines(text, maxLines) }
