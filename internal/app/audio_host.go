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
)

const (
	pageAudio        pageID      = "audio"
	overlayDictation overlayKind = "dictation"

	audioReadLimit       = 10 * time.Second
	audioAfterError      = 15 * time.Second
	dictationMaxLimit    = 180 * time.Second
	dictationTickSpacing = 250 * time.Millisecond
)

// audioHost coordinates background Audio/Media snapshots and live Phase-1 Dictation
// recording/transcription state without ever touching uiState private fields.
// Strictly encapsulated: zero exported fields.
type audioHost struct {
	views backgroundRead[page.ShowAudio]

	mu          sync.Mutex
	next        time.Time
	ready       []func(*App)
	lastTick    time.Time
	savedTarget *textTarget

	// One run is a recording and its transcription. An answer of an earlier run is dropped.
	run    int
	cancel context.CancelFunc
	state  string    // of the run: recording, transcribing, or idle
	stopAt time.Time // when the recording stops by itself
	runCtx context.Context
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

func (h *audioHost) readAt(at time.Time) {
	h.mu.Lock()
	h.next = at
	h.mu.Unlock()
}

func (h *audioHost) startReading(now time.Time) bool {
	return h.due(now) && h.views.begin(0, true, now)
}

func (h *audioHost) read(show page.ShowAudio) { h.views.finish(show) }

func (h *audioHost) found() (page.ShowAudio, bool) { return h.views.take() }

// beginRun starts a new recording run and ends the one before it.
func (h *audioHost) beginRun() context.Context {
	h.endRun()
	h.mu.Lock()
	defer h.mu.Unlock()
	h.runCtx, h.cancel = context.WithCancel(context.Background())
	return h.runCtx
}

// recording says that the microphone of this run is on, and when it goes off by itself.
func (h *audioHost) recording(stopAt time.Time) {
	h.mu.Lock()
	h.state, h.stopAt = domain.DictationRecording, stopAt
	h.mu.Unlock()
}

// transcribing moves a recording on to its transcription. It is false when nothing records.
func (h *audioHost) transcribing() (ctx context.Context, run int, ok bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.state != domain.DictationRecording {
		return nil, 0, false
	}
	h.state = domain.DictationTranscribing
	return h.runCtx, h.run, true
}

// finishRun ends a run whose answer is in. It is false when that run was ended before.
func (h *audioHost) finishRun(run int) bool {
	h.mu.Lock()
	current := h.run == run
	h.mu.Unlock()
	if current {
		h.endRun()
	}
	return current
}

// endRun stops what the run still does. Its answer is dropped when it comes.
func (h *audioHost) endRun() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cancel != nil {
		h.cancel()
	}
	h.run++
	h.runCtx, h.cancel = nil, nil
	h.state, h.stopAt = domain.DictationIdle, time.Time{}
}

func (h *audioHost) runningLocked() bool {
	return h.state == domain.DictationRecording || h.state == domain.DictationTranscribing
}

func (h *audioHost) running() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.runningLocked()
}

func (h *audioHost) isTranscribing() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.state == domain.DictationTranscribing
}

func (h *audioHost) recordedEnough(now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.state == domain.DictationRecording && !now.Before(h.stopAt)
}

func (h *audioHost) setTarget(tgt *textTarget) {
	h.mu.Lock()
	h.savedTarget = tgt
	h.mu.Unlock()
}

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
	if !h.runningLocked() {
		return false
	}
	if now.Sub(h.lastTick) < dictationTickSpacing {
		return false
	}
	h.lastTick = now
	return true
}

func (u *uiState) audioInterval() time.Duration {
	return time.Duration(max(1, min(60, u.settingInt(domain.AudioPollSecondsSetting, 2)))) * time.Second
}

func (u *uiState) audioInNavigation() bool {
	return u.settingBool(domain.AudioPageSetting, true)
}

func (u *uiState) audioPickerItems() []picker.Item {
	if !u.audioInNavigation() {
		return nil
	}
	return []picker.Item{{
		ID:     "page:" + string(pageAudio),
		Label:  "♪ Audio (Now Playing, Devices, Volume & Dictation)",
		Badge:  "g &",
		Detail: "Control playing media apps, switch output/input audio devices, adjust volume/mute, and browse Dictation Bank",
		Color:  "emerald",
	}}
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
	case "ui.dictation.insert_focused":
		text := strings.TrimSpace(domain.FormatValue(args["text"]))
		if text == "" {
			return dispatch.Result{Message: "Empty dictation text"}, true, nil
		}
		if tgt, ok := a.activeTextTarget(true); ok {
			tgt.insert(text, false)
			return dispatch.Result{Message: "Inserted dictation into " + tgt.label()}, true, nil
		}
		a.storeRegister(domain.RegUnnamed, domain.RegisterEntry{
			Kind:  domain.RegisterText,
			Text:  text,
			Label: domain.DictationTitle(text),
		})
		return dispatch.Result{Message: "No textbox focused; stored dictation in unnamed register"}, true, nil
	}
	return dispatch.Result{}, false, nil
}

// audioDue reports whether the Audio page or active Dictation modal needs a frame redraw.
func (a *App) audioDue(now time.Time) bool {
	if a.audio == nil {
		return false
	}
	if a.ui.currentOverlay() == overlayDictation && a.audio.ticking(now) {
		return true
	}
	return a.ui.onPage(pageAudio) && a.audio.due(now)
}

// drainAudioEvents applies completed async audio/dictation callbacks on the UI thread.
func (a *App) drainAudioEvents() {
	if a.audio == nil {
		return
	}
	for _, fn := range a.audio.take() {
		fn(a)
	}
	a.watchDictation(time.Now())
}

// feedAudio runs before each frame on hosted pages to refresh Audio page snapshots when open.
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

// triggerAudioRefreshNow triggers an immediate refresh of the Audio page after a mutation.
func (a *App) triggerAudioRefreshNow() {
	if a.audio != nil {
		a.audio.readAt(time.Time{})
		a.markDirty()
	}
}

// openDictationModal launches the global Phase-1 Dictation dialog stacked cleanly over any
// page, insert textbox, form, or modal via Bright's reusable dialogStack.
func (a *App) openDictationModal(args map[string]any) dispatch.Result {
	if a.audio == nil {
		a.audio = newAudioHost()
	}
	a.endDictation() // one recording at a time: an open one gives way
	var captured *textTarget
	hasFocused := false
	targetLabel := ""
	if tgt, ok := a.activeTextTarget(true); ok {
		copyTgt := tgt
		captured = &copyTgt
		hasFocused = true
		targetLabel = tgt.label()
	}
	a.audio.setTarget(captured)

	// Determine target pane (explicit arg > currently focused pane > first live pane).
	paneID := strings.TrimSpace(domain.FormatValue(args["paneId"]))
	paneTitle := ""
	if paneID == "" {
		if rec, ok := a.focusedRecord(); ok && rec.Kind == "pane" {
			paneID = rec.ID
			paneTitle = cmp.Or(rec.Title(), rec.ID)
		}
	}
	if paneID == "" && a.mux != nil {
		for _, p := range a.mux.List() {
			if p.Alive {
				paneID = p.ID
				paneTitle = cmp.Or(a.paneTitleByID(p.ID), p.Title, p.ID)
				break
			}
		}
	} else if paneID != "" && paneTitle == "" {
		paneTitle = cmp.Or(a.paneTitleByID(paneID), paneID)
	}

	// Determine initial destination route.
	route := strings.TrimSpace(domain.FormatValue(args["route"]))
	if route == "" {
		pref := a.ui.settingString(domain.DictationDefaultRouteSetting, domain.DictationRouteFocused)
		route = domain.NormalizeDictationRoute(pref)
		if route == domain.DictationRouteFocused && !hasFocused {
			if paneID != "" {
				route = domain.DictationRoutePane
			} else {
				route = domain.DictationRouteBank
			}
		}
	} else {
		route = domain.NormalizeDictationRoute(route)
	}

	device := strings.TrimSpace(domain.FormatValue(args["device"]))
	cap := domain.DictationCapability{}
	if a.dispatcher != nil {
		cap = a.dispatcher.DictationCapability(a.ctxBG())
	}

	sess := domain.DictationSession{
		State:        domain.DictationIdle,
		Device:       device,
		Route:        route,
		HasFocused:   hasFocused,
		TargetLabel:  targetLabel,
		TargetPaneID: paneID,
		TargetPane:   paneTitle,
		Capability:   cap,
	}

	nest := a.ui.hasOverlay()
	open := a.openDialog
	if nest {
		open = a.pushDialog
	}
	open(overlayDictation, audio.DictationSpec(sess), func(answer any) {
		a.handleDictationDialogAnswer(answer)
	})

	autostart := false
	if b, ok := args["autostart"].(bool); ok {
		autostart = b
	}
	if autostart && cap.Available {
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

// dictationOpen is true while the Dictation modal shows, also below a picker that it opened.
func (o *overlays) dictationOpen() bool {
	return o.dialogOpen() && o.hosted.dialogHolds(overlayDictation)
}

// tellDictation reaches the Dictation modal also while a picker is on top of it.
func (a *App) tellDictation(in page.Intent) {
	if a.ui.currentOverlay() == overlayDictation {
		a.tellOpenModal(in)
		return
	}
	if !a.over.dictationOpen() {
		return
	}
	if p, ok := a.hosted.dialogOf(overlayDictation); ok {
		a.do(p, in)
	}
}

func (a *App) dictationFailed(what string, err error) {
	a.tellDictation(page.DictationProgress{State: domain.DictationFailed, Error: err.Error()})
	a.ui.setStatus(what+": "+err.Error(), true)
}

// endDictation drops the recording or transcription that still runs, and closes the microphone.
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

// watchDictation stops a recording that is as long as the settings allow, and one whose modal
// is gone: another overlay can take its place without closing it.
func (a *App) watchDictation(now time.Time) {
	switch {
	case !a.audio.running():
	case !a.over.dictationOpen():
		a.endDictation()
		a.ui.setStatus("Dictation stopped: its modal was closed", false)
		a.markDirty()
	case a.audio.recordedEnough(now):
		a.transcribeDictation("Reached the longest recording; transcribing dictation…")
		a.markDirty()
	}
}

func (a *App) toggleDictationRecording(device string) {
	switch {
	case a.dispatcher == nil:
	case a.audio.isTranscribing():
		a.ui.setStatus("Still transcribing… press esc to cancel", false)
	case a.audio.running():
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

// transcribeDictation stops the recording and transcribes it in the background.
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
			a.tellDictation(page.DictationTranscribed{Transcript: transcript, Backend: backend, Device: rec.Device(), AudioPath: wavPath, DurationSec: durSec})
			if transcript == "" {
				a.ui.setStatus("Transcription returned no speech — try again or press i to type", false)
			} else {
				a.ui.setStatus(fmt.Sprintf("Transcribed via %s (%ds) — press enter to route", backend, durSec), false)
			}
		})
	}()
}

func (a *App) pickDictationTargetPane() {
	var items []picker.Item
	if a.mux != nil {
		for _, p := range a.mux.List() {
			if !p.Alive {
				continue
			}
			title := cmp.Or(a.paneTitleByID(p.ID), p.Title, p.ID)
			items = append(items, picker.Item{
				ID:     p.ID,
				Label:  title,
				Badge:  cmp.Or(p.Harness, "pane"),
				Detail: cmp.Or(p.Status, "running"),
				Color:  "violet",
			})
		}
	}
	if len(items) == 0 {
		a.ui.setStatus("No live agent panes running", true)
		return
	}
	a.openPickerWith(picker.Ask{
		Title:  "Dictation Target Agent Pane",
		Hint:   "Choose which live pane receives the dictated text",
		Items:  items,
		Insert: true,
	}, true, true, func(chosen picker.Item) {
		a.tellDictation(page.DictationPaneChosen{PaneID: chosen.ID, Title: chosen.Label})
		a.ui.setStatus("Dictation target pane -> "+chosen.Label, false)
	})
}

func (a *App) pickDictationFromBank() {
	if a.audio.running() {
		a.ui.setStatus("Finish the recording first, then pull from the Dictation Bank", true)
		return
	}
	recs := a.lib.latestRecords(domain.DictationKind, 40)
	if len(recs) == 0 {
		a.ui.setStatus("Dictation History Bank is empty", false)
		return
	}
	items := make([]picker.Item, 0, len(recs))
	byID := make(map[string]domain.Record, len(recs))
	for _, r := range recs {
		byID[r.ID] = r
		items = append(items, picker.Item{
			ID:     r.ID,
			Label:  r.Title(),
			Badge:  cmp.Or(r.StringProp("route"), "bank"),
			Detail: cmp.Or(strings.Join(strings.Fields(r.StringProp("transcript")), " "), r.Title()),
			Color:  "emerald",
		})
	}
	a.openPickerWith(picker.Ask{
		Title:  "Pull from Dictation History Bank",
		Hint:   "Select a saved dictation to load into the modal for editing or routing",
		Items:  items,
		Insert: true,
	}, true, true, func(chosen picker.Item) {
		rec, ok := byID[chosen.ID]
		if !ok {
			return
		}
		txt := cmp.Or(strings.TrimSpace(rec.StringProp("transcript")), rec.Title())
		a.tellDictation(page.DictationLoaded{RecordID: rec.ID, Title: rec.Title(), Transcript: txt})
		a.ui.setStatus("Loaded from Dictation Bank: "+rec.Title(), false)
	})
}

func (a *App) completeDictationSubmit(ans audio.DictationSubmit) {
	txt := strings.TrimSpace(ans.Transcript)
	if txt == "" {
		return
	}
	a.endDictation() // a transcription that still runs has nowhere to go now
	route := domain.NormalizeDictationRoute(ans.Route)
	tgt, hasTarget := a.audio.getTarget()
	a.audio.setTarget(nil)

	targetLabel := ""
	targetPaneID := strings.TrimSpace(ans.TargetPaneID)

	// Always store in unnamed register for immediate paste reuse.
	a.storeRegister(domain.RegUnnamed, domain.RegisterEntry{
		Kind:  domain.RegisterText,
		Text:  txt,
		Label: domain.DictationTitle(txt),
	})

	switch route {
	case domain.DictationRouteFocused:
		if hasTarget {
			tgt.insert(txt, false)
			targetLabel = tgt.label()
		} else if curTgt, ok := a.activeTextTarget(true); ok {
			curTgt.insert(txt, false)
			targetLabel = curTgt.label()
		} else {
			route = domain.DictationRouteBank
			targetLabel = "Dictation Bank (no element focused)"
		}
	case domain.DictationRoutePane:
		if targetPaneID != "" && a.dispatcher != nil {
			if _, err := a.dispatcher.Execute(a.ctxBG(), "pane.send", map[string]any{"id": targetPaneID, "text": txt}); err != nil {
				a.ui.setStatus("Could not send to pane: "+err.Error(), true)
				route = domain.DictationRouteBank
			} else {
				targetLabel = cmp.Or(a.paneTitleByID(targetPaneID), targetPaneID)
			}
		} else {
			route = domain.DictationRouteBank
			targetLabel = "Dictation Bank (no pane selected)"
		}
	default:
		targetLabel = "Dictation History Bank"
	}

	// Always persist (or update) in the Dictation History Bank so every dictation is findable & reusable!
	if a.dispatcher != nil {
		if ans.RecordID != "" && a.store != nil {
			_, _ = a.store.Patch(a.ctxBG(), domain.Ref{Kind: domain.DictationKind, ID: ans.RecordID}, map[string]any{
				"transcript":   txt,
				"title":        domain.DictationTitle(txt),
				"route":        route,
				"targetLabel":  targetLabel,
				"targetPaneId": targetPaneID,
				"status":       domain.DictationRouted,
			})
		} else {
			saveArgs := map[string]any{
				"transcript":  txt,
				"route":       route,
				"targetLabel": targetLabel,
				"device":      ans.Device,
				"backend":     cmp.Or(ans.Backend, "manual"),
				"durationSec": ans.DurationSec,
				"audioPath":   ans.AudioPath,
			}
			if targetPaneID != "" {
				saveArgs["paneId"] = targetPaneID
			}
			if projID := a.ui.activeProjectID(); projID != "" {
				saveArgs["projectId"] = projID
			}
			_, _ = a.dispatcher.Execute(a.ctxBG(), "dictation.save", saveArgs)
		}
		a.refreshCacheIfNeeded()
	}

	switch route {
	case domain.DictationRouteFocused:
		a.ui.setStatus("Inserted dictation into "+cmp.Or(targetLabel, "focused element")+" (also saved to Bank)", false)
	case domain.DictationRoutePane:
		a.ui.setStatus("Sent dictation to pane "+cmp.Or(targetLabel, targetPaneID)+" (also saved to Bank)", false)
	default:
		a.ui.setStatus("Saved dictation to History Bank: "+domain.DictationTitle(txt), false)
	}
}
