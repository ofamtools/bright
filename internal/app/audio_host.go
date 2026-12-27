package app

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"bright/internal/dispatch"
	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/audio"
	"bright/internal/page/picker"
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
	session     domain.DictationSession
	lastTick    time.Time
	savedTarget *textTarget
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

func (h *audioHost) setSession(sess domain.DictationSession) {
	h.mu.Lock()
	h.session = sess
	h.mu.Unlock()
}

func (h *audioHost) getSession() domain.DictationSession {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.session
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
	st := h.session.State
	if st != domain.DictationRecording && st != domain.DictationTranscribing {
		return false
	}
	if now.Sub(h.lastTick) < dictationTickSpacing {
		return false
	}
	h.lastTick = now
	return true
}

func (a *App) audioInterval() time.Duration {
	return time.Duration(max(1, min(60, a.settingInt(domain.AudioPollSecondsSetting, 2)))) * time.Second
}

func (a *App) audioInNavigation() bool {
	return a.settingBool(domain.AudioPageSetting, true)
}

func (a *App) audioPickerItems() []picker.Item {
	if !a.audioInNavigation() {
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
	every := a.audioInterval()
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
	a.audio.setSession(sess)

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
		if a.dispatcher != nil {
			a.dispatcher.AudioService().CancelRecording()
		}
		sess := a.audio.getSession()
		sess.State = domain.DictationIdle
		a.audio.setSession(sess)
		a.audio.setTarget(nil)
	}
}

func (a *App) pushDictationSession(sess domain.DictationSession) {
	a.audio.setSession(sess)
	if a.ui.currentOverlay() == overlayDictation {
		a.tellOpenModal(page.ShowDictation{Session: sess})
	}
}

func (a *App) toggleDictationRecording(device string) {
	if a.dispatcher == nil {
		return
	}
	svc := a.dispatcher.AudioService()
	sess := a.audio.getSession()
	if device != "" {
		sess.Device = device
	}

	if recording, _, _ := svc.IsRecording(); recording {
		// Stop recording and transcribe asynchronously.
		sess.State = domain.DictationTranscribing
		sess.Error = ""
		a.pushDictationSession(sess)
		a.setStatus("Transcribing dictation…", false)

		go func() {
			wavPath, durSec, devUsed, err := svc.StopRecording()
			if err != nil {
				a.audio.later(func(a *App) {
					cur := a.audio.getSession()
					cur.State = domain.DictationFailed
					cur.Error = err.Error()
					a.pushDictationSession(cur)
					a.setStatus("Dictation failed: "+err.Error(), true)
				})
				a.markDirty()
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), dictationMaxLimit)
			defer cancel()
			cfg := a.dispatcher.DictationConfig(ctx)
			transcript, backend, err := svc.Transcribe(ctx, cfg, wavPath)
			a.audio.later(func(a *App) {
				cur := a.audio.getSession()
				cur.AudioPath = wavPath
				cur.DurationSec = durSec
				if devUsed != "" {
					cur.Device = devUsed
				}
				if err != nil {
					cur.State = domain.DictationFailed
					cur.Error = err.Error()
					a.pushDictationSession(cur)
					a.setStatus("Transcription failed: "+err.Error(), true)
					return
				}
				cur.Backend = backend
				cur.Transcript = transcript
				cur.State = domain.DictationReady
				cur.Error = ""
				a.pushDictationSession(cur)
				if transcript == "" {
					a.setStatus("Transcription returned no speech — try again or press i to type", false)
				} else {
					a.setStatus(fmt.Sprintf("Transcribed via %s (%ds) — press enter to route", backend, durSec), false)
				}
			})
			a.markDirty()
		}()
		return
	}

	// Start recording asynchronously.
	if !sess.Capability.Available {
		sess.State = domain.DictationFailed
		sess.Error = cmp.Or(sess.Capability.SetupHint, "no local recorder/STT backend detected")
		a.pushDictationSession(sess)
		a.setStatus(sess.Error, true)
		return
	}

	wavPath, startedAt, err := svc.StartRecording(context.Background(), sess.Device)
	if err != nil {
		sess.State = domain.DictationFailed
		sess.Error = err.Error()
		a.pushDictationSession(sess)
		a.setStatus("Could not start recording: "+err.Error(), true)
		return
	}
	sess.State = domain.DictationRecording
	sess.StartedAt = startedAt
	sess.AudioPath = wavPath
	sess.Error = ""
	a.pushDictationSession(sess)
	a.setStatus("Recording audio… press space or r to stop", false)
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
		a.setStatus("No live agent panes running", true)
		return
	}
	a.openPickerWith(picker.Ask{
		Title:  "Dictation Target Agent Pane",
		Hint:   "Choose which live pane receives the dictated text",
		Items:  items,
		Insert: true,
	}, true, true, func(chosen picker.Item) {
		sess := a.audio.getSession()
		sess.TargetPaneID = chosen.ID
		sess.TargetPane = chosen.Label
		sess.Route = domain.DictationRoutePane
		a.pushDictationSession(sess)
		a.setStatus("Dictation target pane -> "+chosen.Label, false)
	})
}

func (a *App) pickDictationFromBank() {
	recs := a.latestRecords(domain.DictationKind, 40)
	if len(recs) == 0 {
		a.setStatus("Dictation History Bank is empty", false)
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
		sess := a.audio.getSession()
		sess.RecordID = rec.ID
		sess.Transcript = txt
		sess.State = domain.DictationReady
		a.audio.setSession(sess)
		a.tellOpenModal(page.DictationLoaded{RecordID: rec.ID, Title: rec.Title(), Transcript: txt})
		a.setStatus("Loaded from Dictation Bank: "+rec.Title(), false)
	})
}

func (a *App) completeDictationSubmit(ans audio.DictationSubmit) {
	txt := strings.TrimSpace(ans.Transcript)
	if txt == "" {
		return
	}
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
				a.setStatus("Could not send to pane: "+err.Error(), true)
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
			if projID := a.activeProjectID(); projID != "" {
				saveArgs["projectId"] = projID
			}
			_, _ = a.dispatcher.Execute(a.ctxBG(), "dictation.save", saveArgs)
		}
		a.refreshCacheIfNeeded()
	}

	switch route {
	case domain.DictationRouteFocused:
		a.setStatus("Inserted dictation into "+cmp.Or(targetLabel, "focused element")+" (also saved to Bank)", false)
	case domain.DictationRoutePane:
		a.setStatus("Sent dictation to pane "+cmp.Or(targetLabel, targetPaneID)+" (also saved to Bank)", false)
	default:
		a.setStatus("Saved dictation to History Bank: "+domain.DictationTitle(txt), false)
	}
}
