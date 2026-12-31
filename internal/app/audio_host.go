package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/audio"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/promptbank"
)

const (
	pageAudio            pageID      = "audio"
	overlayDictation     overlayKind = "dictation"
	audioReadLimit                   = 10 * time.Second
	audioAfterError                  = 15 * time.Second
	dictationMaxLimit                = 180 * time.Second
	dictationTickSpacing             = 250 * time.Millisecond
)

// audioHost coordinates background Audio/Media snapshots and live Phase-1 Dictation
// recording/transcription state without touching uiState private fields.
type audioHost struct {
	views       backgroundRead[page.ShowAudio]
	mu          sync.Mutex
	next        time.Time
	ready       []func(*App)
	lastTick    time.Time
	savedTarget *textTarget
	run         int
	cancel      context.CancelFunc
	state       string
	stopAt      time.Time
	runCtx      context.Context
}

func newAudioHost() *audioHost { return &audioHost{} }
func (h *audioHost) later(fn func(*App)) {
	h.mu.Lock()
	h.ready = append(h.ready, fn)
	h.mu.Unlock()
}
func (h *audioHost) take() []func(*App) {
	h.mu.Lock()
	out := h.ready
	h.ready = nil
	h.mu.Unlock()
	return out
}
func (h *audioHost) due(now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return !now.Before(h.next)
}
func (h *audioHost) readAt(at time.Time) { h.mu.Lock(); h.next = at; h.mu.Unlock() }
func (h *audioHost) startReading(now time.Time) bool {
	return h.due(now) && h.views.begin(0, true, now)
}
func (h *audioHost) read(show page.ShowAudio)      { h.views.finish(show) }
func (h *audioHost) found() (page.ShowAudio, bool) { return h.views.take() }
func (h *audioHost) beginRun() context.Context {
	h.endRun()
	h.mu.Lock()
	defer h.mu.Unlock()
	h.runCtx, h.cancel = context.WithCancel(context.Background())
	return h.runCtx
}
func (h *audioHost) recording(stopAt time.Time) {
	h.mu.Lock()
	h.state, h.stopAt = domain.DictationRecording, stopAt
	h.mu.Unlock()
}
func (h *audioHost) transcribing() (context.Context, int, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.state != domain.DictationRecording {
		return nil, 0, false
	}
	h.state = domain.DictationTranscribing
	return h.runCtx, h.run, true
}
func (h *audioHost) finishRun(run int) bool {
	h.mu.Lock()
	current := h.run == run
	h.mu.Unlock()
	if current {
		h.endRun()
	}
	return current
}
func (h *audioHost) endRun() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cancel != nil {
		h.cancel()
	}
	h.run++
	h.runCtx, h.cancel, h.state, h.stopAt = nil, nil, domain.DictationIdle, time.Time{}
}
func (h *audioHost) runState() (string, time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.state, h.stopAt
}
func (h *audioHost) running() bool {
	st, _ := h.runState()
	return st == domain.DictationRecording || st == domain.DictationTranscribing
}
func (h *audioHost) setTarget(tgt *textTarget) { h.mu.Lock(); h.savedTarget = tgt; h.mu.Unlock() }
func (h *audioHost) getTarget() (textTarget, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.savedTarget == nil {
		return textTarget{}, false
	}
	return *h.savedTarget, true
}
func (h *audioHost) ticking(now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	active := h.state == domain.DictationRecording || h.state == domain.DictationTranscribing
	if !active || now.Sub(h.lastTick) < dictationTickSpacing {
		return false
	}
	h.lastTick = now
	return true
}

func (u *uiState) audioInterval() time.Duration {
	return time.Duration(max(1, min(60, u.settingInt(domain.AudioPollSecondsSetting, 2)))) * time.Second
}
func (u *uiState) audioInNavigation() bool { return u.settingBool(domain.AudioPageSetting, true) }
func (u *uiState) audioPickerItems() []picker.Item {
	if !u.audioInNavigation() {
		return nil
	}
	return []picker.Item{{
		ID: "page:" + string(pageAudio), Label: "♪ Audio (Now Playing, Devices, Volume & Dictation)", Badge: "g &",
		Detail: "Control playing media apps, switch output/input audio devices, adjust volume/mute, and browse Dictation Bank", Color: "emerald",
	}}
}

// focusedPaneID returns the currently focused pane ID across live PTY, card modal,
// Agents, By Pane, and any page focused on a pane or turn record.
func (a *App) focusedPaneID() string {
	if a.ui.inTerminal() && a.ui.attachedPane() != "" {
		return a.ui.attachedPane()
	}
	if a.ui.showsOverlay(overlayCard) {
		if pid := a.cardModalTargetPane(); pid != "" {
			return pid
		}
	}
	if a.ui.onPage(pageAgents) {
		if pid, _, ok := a.focusedDetachedAgentPane(); ok {
			return pid
		}
	}
	if rec, ok := a.focusedRecord(); ok {
		if rec.Kind == "pane" {
			return rec.ID
		}
		if pid := rec.StringProp("paneId"); pid != "" {
			return pid
		}
	}
	return ""
}

func (a *App) livePaneOptions() []promptbank.PaneOption {
	if a.mux == nil {
		return nil
	}
	var out []promptbank.PaneOption
	for _, p := range a.mux.List() {
		if p.Alive {
			out = append(out, promptbank.PaneOption{ID: p.ID, Title: cmp.Or(a.paneTitleByID(p.ID), p.Title, p.ID), Harness: p.Harness, Status: p.Status})
		}
	}
	return out
}

func (a *App) openAudio(part string) dispatch.Result {
	a.switchPage(pageAudio)
	if part != "" {
		a.tell(pageAudio, page.ShowAudioPart{Part: part})
	}
	a.audio.readAt(time.Time{})
	return dispatch.Result{Message: "Page -> Audio & Media"}
}

func (a *App) audioAction(actionID string, args map[string]any) (dispatch.Result, bool, error) {
	switch actionID {
	case "ui.page.audio":
		return a.openAudio(domain.FormatValue(args["part"])), true, nil
	case "dictation.open":
		return a.openDictationModal(args), true, nil
	case "prompt.send":
		return a.handlePromptSendAction(args)
	case "ui.dictation.insert_focused":
		text := strings.TrimSpace(domain.FormatValue(args["text"]))
		if text == "" {
			return dispatch.Result{Message: "Empty dictation text"}, true, nil
		}
		if tgt, ok := a.activeTextTarget(true); ok {
			tgt.insert(text, false)
			return dispatch.Result{Message: "Inserted dictation into " + tgt.label()}, true, nil
		}
		a.storeRegister(domain.RegUnnamed, domain.RegisterEntry{Kind: domain.RegisterText, Text: text, Label: domain.DictationTitle(text)})
		return dispatch.Result{Message: "No textbox focused; stored dictation in unnamed register"}, true, nil
	}
	return dispatch.Result{}, false, nil
}

func (a *App) audioDue(now time.Time) bool {
	return a.audio != nil && ((a.ui.currentOverlay() == overlayDictation && a.audio.ticking(now)) || (a.ui.onPage(pageAudio) && a.audio.due(now)))
}

func (a *App) drainAudioEvents() {
	if a.audio == nil {
		return
	}
	for _, fn := range a.audio.take() {
		fn(a)
	}
	a.watchDictation(time.Now())
}

func (a *App) feedAudio(now time.Time) {
	if a.audio == nil {
		return
	}
	a.drainAudioEvents()
	if !a.ui.onPage(pageAudio) || a.dispatcher == nil {
		return
	}
	if read, ok := a.audio.found(); ok {
		a.tell(pageAudio, read)
	}
	if !a.audio.startReading(now) {
		return
	}
	every := a.ui.audioInterval()
	a.audio.readAt(now.Add(every))
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), audioReadLimit)
		defer cancel()
		view, err := a.dispatcher.AudioView(ctx)
		if err != nil {
			a.audio.readAt(time.Now().Add(max(every, audioAfterError)))
		}
		a.audio.read(page.ShowAudio{View: view, Err: err})
		a.markDirty()
	}()
}

func (a *App) triggerAudioRefreshNow() {
	if a.audio != nil {
		a.audio.readAt(time.Time{})
		a.markDirty()
	}
}

func (a *App) openDictationModal(args map[string]any) dispatch.Result {
	if a.audio == nil {
		a.audio = newAudioHost()
	}
	a.endDictation()
	var captured *textTarget
	hasFocused, targetLabel := false, ""
	if tgt, ok := a.activeTextTarget(true); ok {
		copyTgt := tgt
		captured, hasFocused, targetLabel = &copyTgt, true, tgt.label()
	}
	a.audio.setTarget(captured)
	paneID := cmp.Or(strings.TrimSpace(domain.FormatValue(args["paneId"])), a.focusedPaneID())
	if paneID == "" {
		if live := a.livePaneOptions(); len(live) > 0 {
			paneID = live[0].ID
		}
	}
	route := domain.NormalizeDictationRoute(cmp.Or(strings.TrimSpace(domain.FormatValue(args["route"])), a.ui.settingString(domain.DictationDefaultRouteSetting, domain.DictationRouteFocused)))
	if strings.TrimSpace(domain.FormatValue(args["route"])) == "" && route == domain.DictationRouteFocused && !hasFocused {
		route = domain.DictationRouteBank
		if paneID != "" {
			route = domain.DictationRoutePane
		}
	}
	device, cap := strings.TrimSpace(domain.FormatValue(args["device"])), domain.DictationCapability{}
	if a.dispatcher != nil {
		cap = a.dispatcher.DictationCapability(a.ctxBG())
	}
	sess := domain.DictationSession{
		State: domain.DictationIdle, Device: device, Route: route, HasFocused: hasFocused,
		TargetLabel: targetLabel, TargetPaneID: paneID, TargetPane: cmp.Or(a.paneTitleByID(paneID), paneID), Capability: cap,
	}
	open := a.openDialog
	if a.ui.hasOverlay() {
		open = a.pushDialog
	}
	open(overlayDictation, audio.DictationSpec(sess), a.handleDictationDialogAnswer)
	if autostart, ok := args["autostart"].(bool); ok && autostart && cap.Available {
		a.toggleDictationRecording(device)
	}
	return dispatch.Result{Message: "Opened Dictation modal"}
}

func (a *App) handleDictationDialogAnswer(answer any) {
	switch ans := answer.(type) {
	case audio.DictationToggleRecord:
		a.toggleDictationRecording(ans.Device)
	case audio.DictationPickPane:
		a.pickDictationTargetPane()
	case audio.DictationPickBank:
		a.pickDictationFromBank()
	case audio.DictationSubmit:
		a.completeDictationSubmit(ans)
	case audio.DictationCancel:
		a.endDictation()
		a.audio.setTarget(nil)
	}
}

func (o *overlays) dictationOpen() bool {
	return o.dialogOpen() && o.hosted.dialogHolds(overlayDictation)
}

func (a *App) tellDictation(in page.Intent) {
	if a.ui.currentOverlay() == overlayDictation {
		a.tellOpenModal(in)
	} else if a.over.dictationOpen() {
		if p, ok := a.hosted.dialogOf(overlayDictation); ok {
			a.do(p, in)
		}
	}
}

func (a *App) dictationFailed(what string, err error) {
	a.tellDictation(page.DictationProgress{State: domain.DictationFailed, Error: err.Error()})
	a.ui.setStatus(what+": "+err.Error(), true)
}

func (a *App) endDictation() {
	if a.audio == nil || !a.audio.running() {
		return
	}
	if a.dispatcher != nil {
		a.dispatcher.AudioService().CancelRecording()
	}
	a.audio.endRun()
	a.tellDictation(page.DictationProgress{State: domain.DictationIdle})
}

func (a *App) watchDictation(now time.Time) {
	st, stopAt := a.audio.runState()
	switch {
	case st != domain.DictationRecording && st != domain.DictationTranscribing:
	case !a.over.dictationOpen():
		a.endDictation()
		a.ui.setStatus("Dictation stopped: its modal was closed", false)
		a.markDirty()
	case st == domain.DictationRecording && !now.Before(stopAt):
		a.transcribeDictation("Reached the longest recording; transcribing dictation…")
		a.markDirty()
	}
}

func (a *App) toggleDictationRecording(device string) {
	st, _ := a.audio.runState()
	switch {
	case a.dispatcher == nil:
	case st == domain.DictationTranscribing:
		a.ui.setStatus("Still transcribing… press esc to cancel", false)
	case st == domain.DictationRecording:
		a.transcribeDictation("Transcribing dictation…")
	default:
		a.recordDictation(device)
	}
}

func (a *App) recordDictation(device string) {
	cfg := a.dispatcher.DictationConfig(a.ctxBG())
	svc := a.dispatcher.AudioService()
	if ready := svc.DetectDictation(cfg); !ready.Available {
		a.dictationFailed("Could not start recording", errors.New(cmp.Or(ready.SetupHint, "no local recorder/STT backend detected")))
		return
	}
	wavPath, startedAt, err := svc.StartRecording(a.audio.beginRun(), device)
	if err != nil {
		a.audio.endRun()
		a.dictationFailed("Could not start recording", err)
		return
	}
	a.audio.recording(startedAt.Add(time.Duration(cfg.MaxSeconds) * time.Second))
	a.tellDictation(page.DictationProgress{State: domain.DictationRecording, StartedAt: startedAt, Device: device, AudioPath: wavPath})
	a.ui.setStatus("Recording audio… press space or r to stop", false)
}

func (a *App) transcribeDictation(status string) {
	ctx, run, ok := a.audio.transcribing()
	if !ok {
		return
	}
	a.tellDictation(page.DictationProgress{State: domain.DictationTranscribing})
	a.ui.setStatus(status, false)
	svc := a.dispatcher.AudioService()
	rec := svc.TakeRecording()
	if rec == nil {
		a.audio.endRun()
		a.dictationFailed("Dictation failed", errors.New("no active dictation recording"))
		return
	}
	go func() {
		defer a.markDirty()
		wavPath, durSec, err := rec.Stop()
		if err != nil {
			a.audio.later(func(a *App) {
				if a.audio.finishRun(run) {
					a.dictationFailed("Dictation failed", err)
				}
			})
			return
		}
		limited, cancel := context.WithTimeout(ctx, dictationMaxLimit)
		defer cancel()
		transcript, backend, err := svc.Transcribe(limited, a.dispatcher.DictationConfig(limited), wavPath)
		a.audio.later(func(a *App) {
			if !a.audio.finishRun(run) {
				return
			}
			if err != nil {
				a.dictationFailed("Transcription failed", err)
				return
			}
			savedID := a.saveDictationToBank(transcript, domain.DictationRouteBank, "", "", rec.Device(), backend, wavPath, durSec)
			a.tellDictation(page.DictationTranscribed{Transcript: transcript, Backend: backend, Device: rec.Device(), AudioPath: wavPath, DurationSec: durSec, RecordID: savedID})
			if transcript == "" {
				a.ui.setStatus("Transcription returned no speech — try again or press i to type", false)
			} else {
				a.ui.setStatus(fmt.Sprintf("Saved to bank via %s (%ds) — press enter to send", backend, durSec), false)
			}
		})
	}()
}

func (a *App) pickDictationTargetPane() {
	items := promptbank.PaneItems(a.livePaneOptions(), "")
	if len(items) == 0 {
		a.ui.setStatus("No live agent panes running", true)
		return
	}
	a.openPickerWith(picker.Ask{Title: "Dictation Target Agent Pane", Hint: "Choose which live pane receives the dictated text", Items: items, Insert: true}, true, true, func(chosen picker.Item) {
		a.tellDictation(page.DictationPaneChosen{PaneID: chosen.ID, Title: chosen.Label})
		a.ui.setStatus("Dictation target pane -> "+chosen.Label, false)
	})
}

func (a *App) pickDictationFromBank() {
	if a.audio.running() {
		a.ui.setStatus("Finish the recording first, then pull from the Dictation Bank", true)
		return
	}
	items, byID := promptbank.PickerItems(a.lib.latestRecords("prompt", 120), a.lib.latestRecords(domain.DictationKind, 80), a.ui.isRecordStarred, false)
	if len(items) == 0 {
		a.ui.setStatus("Prompt & Dictation Bank is empty", false)
		return
	}
	a.openPickerWith(picker.Ask{Title: "Pull from Prompts & Dictation Bank", Hint: "Select a saved dictation or prompt to load into the modal", Items: items, Insert: true}, true, true, func(chosen picker.Item) {
		if rec, ok := byID[chosen.ID]; ok {
			a.tellDictation(page.DictationLoaded{RecordID: promptbank.DictationID(rec), Title: rec.Title(), Transcript: domain.PromptText(rec)})
			a.ui.setStatus("Loaded from Bank: "+rec.Title(), false)
		}
	})
}

func (a *App) completeDictationSubmit(ans audio.DictationSubmit) {
	txt := strings.TrimSpace(ans.Transcript)
	if txt == "" {
		return
	}
	a.endDictation()
	route, tgt, hasTarget := domain.NormalizeDictationRoute(ans.Route), textTarget{}, false
	tgt, hasTarget = a.audio.getTarget()
	a.audio.setTarget(nil)
	targetLabel, targetPaneID := "", strings.TrimSpace(ans.TargetPaneID)

	a.storeRegister(domain.RegUnnamed, domain.RegisterEntry{Kind: domain.RegisterText, Text: txt, Label: domain.DictationTitle(txt)})
	switch route {
	case domain.DictationRouteFocused:
		if hasTarget {
			tgt.insert(txt, false)
			targetLabel = tgt.label()
		} else if curTgt, ok := a.activeTextTarget(true); ok {
			curTgt.insert(txt, false)
			targetLabel = curTgt.label()
		} else {
			route, targetLabel = domain.DictationRouteBank, "Dictation Bank (no element focused)"
		}
	case domain.DictationRoutePane:
		if targetPaneID != "" && a.dispatcher != nil {
			sendArgs := map[string]any{"id": targetPaneID, "text": txt}
			if res, err := a.execute(a.ctxBG(), "pane.send", sendArgs); err != nil {
				a.ui.setStatus("Could not send to pane: "+err.Error(), true)
				route = domain.DictationRouteBank
			} else {
				targetLabel = cmp.Or(a.paneTitleByID(targetPaneID), targetPaneID)
				a.reloadCache()
				pid, turnID := replyResultPaneAndTurn("pane.send", sendArgs, res)
				a.advancePaneCardsToLatestTurn(cmp.Or(pid, targetPaneID), turnID)
			}
		} else {
			route, targetLabel = domain.DictationRouteBank, "Dictation Bank (no pane selected)"
		}
	default:
		targetLabel = "Dictation History Bank"
	}

	if a.dispatcher != nil {
		props, kept := map[string]any{"route": route, "targetLabel": targetLabel, "targetPaneId": targetPaneID, "status": domain.DictationRouted}, ans.FromBank
		if !ans.FromBank { // text as it came from the bank is saved already, under the title it has there
			props["transcript"], props["title"] = txt, domain.DictationTitle(txt)
		}
		if ans.RecordID != "" && a.store != nil {
			ctx := a.writeOriginCtx()
			if patched, err := a.store.Patch(ctx, domain.Ref{Kind: domain.DictationKind, ID: ans.RecordID}, props); err == nil {
				kept = true
				if pid := strings.TrimSpace(patched.StringProp("promptId")); pid != "" && !ans.FromBank {
					_, _ = a.store.Patch(ctx, domain.Ref{Kind: "prompt", ID: pid}, map[string]any{"title": props["title"], "body": txt})
				}
			}
		}
		if !kept {
			a.saveDictationToBank(txt, route, targetLabel, targetPaneID, ans.Device, ans.Backend, ans.AudioPath, ans.DurationSec)
		}
		a.refreshCacheIfNeeded()
	}

	switch route {
	case domain.DictationRouteFocused:
		a.ui.setStatus("Inserted dictation into "+cmp.Or(targetLabel, "focused element")+" (also saved to Bank)", false)
	case domain.DictationRoutePane:
		a.ui.setStatus("Sent dictation to pane "+cmp.Or(targetLabel, targetPaneID)+" (also saved to Bank)", false)
	default:
		what := "Saved dictation to History Bank: "
		if ans.FromBank {
			what = "Already in the bank: "
		}
		a.ui.setStatus(what+domain.DictationTitle(txt), false)
	}
}

func (a *App) saveDictationToBank(transcript, route, targetLabel, paneID, device, backend, audioPath string, durSec int) string {
	if strings.TrimSpace(transcript) == "" || a.dispatcher == nil {
		return ""
	}
	args := map[string]any{
		"transcript": transcript, "route": route, "targetLabel": targetLabel,
		"device": device, "backend": cmp.Or(backend, "manual"), "durationSec": durSec, "audioPath": audioPath,
	}
	if paneID != "" {
		args["paneId"] = paneID
	}
	if projID := a.ui.activeProjectID(); projID != "" {
		args["projectId"] = projID
	}
	res, err := a.execute(a.ctxBG(), "dictation.save", args)
	if err != nil {
		return ""
	}
	a.refreshCacheIfNeeded()
	if saved, ok := res.Data.(domain.Record); ok {
		return saved.ID
	}
	return ""
}

func (a *App) handlePromptSendAction(args map[string]any) (dispatch.Result, bool, error) {
	id, dictID, txt := strings.TrimSpace(domain.FormatValue(args["id"])), strings.TrimSpace(domain.FormatValue(args["dictationId"])), strings.TrimSpace(domain.FormatValue(args["text"]))
	if id == "" && dictID == "" && txt == "" {
		a.openPromptSendPicker(args)
		return dispatch.Result{Message: "Opened Saved Prompts & Dictations picker"}, true, nil
	}
	label := domain.DictationTitle(txt)
	if a.store != nil {
		for _, ref := range []domain.Ref{{Kind: "prompt", ID: id}, {Kind: domain.DictationKind, ID: dictID}} {
			if ref.ID == "" {
				continue
			}
			if rec, err := a.stored(a.ctxBG(), ref); err == nil {
				txt, label = cmp.Or(txt, domain.PromptText(rec)), rec.Title()
				break
			}
		}
	}
	if txt == "" {
		return dispatch.Result{}, false, nil
	}
	tgt, hasText := a.activeTextTarget(true)
	msg, err := a.deliverSavedPrompt(txt, label, promptbank.DeliveryOf(args, a.focusedPaneID(), hasText), tgt)
	return dispatch.Result{Message: msg}, true, err
}

func (a *App) openPromptSendPicker(args map[string]any) {
	tgt, hasText := a.activeTextTarget(true)
	to := promptbank.DeliveryOf(args, a.focusedPaneID(), hasText)
	items, byID := promptbank.PickerItems(a.lib.latestRecords("prompt", 120), a.lib.latestRecords(domain.DictationKind, 80), a.ui.isRecordStarred, true)
	textLbl, paneLbl := "", ""
	if to.ToTextbox() {
		textLbl = tgt.label()
	} else if to.ToPane() {
		paneLbl = cmp.Or(a.paneTitleByID(to.PaneID), to.PaneID)
	}
	nest := a.ui.hasOverlay()
	a.openPickerWith(picker.Ask{Title: "Saved Prompts & Dictations", Hint: promptbank.SendHint(textLbl, paneLbl), Items: items, Insert: true}, nest, nest, func(chosen picker.Item) {
		if chosen.ID == promptbank.RecordActionID {
			a.openDictationModal(to.DictationArgs())
		} else if rec, ok := byID[chosen.ID]; ok {
			a.showDelivery(a.deliverSavedPrompt(domain.PromptText(rec), rec.Title(), to, tgt))
		}
	})
}

func (a *App) showDelivery(msg string, err error) {
	if err != nil {
		a.ui.setStatus(err.Error(), true)
	} else if msg != "" {
		a.ui.setStatus(msg, false)
	}
}

func (a *App) sendTextToPane(paneID, txt, label string, submit bool) (string, error) {
	if a.dispatcher == nil {
		return "", errors.New("could not send to pane: nothing runs actions here")
	}
	sendArgs := map[string]any{"id": paneID, "text": txt, "submit": submit}
	res, err := a.execute(a.ctxBG(), "pane.send", sendArgs)
	if err != nil {
		return "", fmt.Errorf("could not send to pane: %w", err)
	}
	a.reloadCache()
	pid, turnID := replyResultPaneAndTurn("pane.send", sendArgs, res)
	a.advancePaneCardsToLatestTurn(cmp.Or(pid, paneID), turnID)
	return "Sent " + label + " to pane " + cmp.Or(a.paneTitleByID(paneID), paneID), nil
}

func (a *App) deliverSavedPrompt(txt, label string, to promptbank.Delivery, tgt textTarget) (string, error) {
	a.storeRegister(domain.RegUnnamed, domain.RegisterEntry{Kind: domain.RegisterText, Text: txt, Label: label})
	switch {
	case to.Target == "clipboard":
		dispatch.CopyClipboard(txt)
		return "Copied to clipboard: " + label, nil
	case to.Target == "register":
		return "Stored in register: " + label, nil
	case to.ToTextbox():
		tgt.insert(txt, false)
		return "Inserted " + label + " into " + tgt.label(), nil
	case to.ToPane():
		return a.sendTextToPane(to.PaneID, txt, label, to.Submit)
	}
	live := a.livePaneOptions()
	if len(live) == 0 {
		dispatch.CopyClipboard(txt)
		return "Copied to clipboard & register: " + label, nil
	}
	a.openPicker("Send "+truncateTitle(label, 36)+" To", "Choose a live pane or copy to clipboard", promptbank.DestinationItems(live), func(dst picker.Item) {
		if pid, ok := strings.CutPrefix(dst.ID, "pane:"); ok {
			a.showDelivery(a.sendTextToPane(pid, txt, label, to.Submit))
			return
		}
		dispatch.CopyClipboard(txt)
		a.ui.setStatus("Copied to clipboard & register: "+label, false)
	})
	return "", nil
}
