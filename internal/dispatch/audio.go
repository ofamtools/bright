package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"ofam.dev/mabuchii/internal/dispatch/redispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-hostkit/audio"
)

func (d *Dispatcher) audioService() *audio.Service {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.audio == nil {
		dir := ""
		if d.store != nil {
			if p := d.store.Path(); filepath.IsAbs(p) {
				dir = filepath.Join(filepath.Dir(p), "dictations")
			}
		}
		if dir == "" {
			dir = filepath.Join(os.TempDir(), "mabuchii-dictations")
		}
		d.audio = audio.NewService(dir)
	}
	return d.audio
}

// AudioService exposes the audio/dictation service to the TUI host.
func (d *Dispatcher) AudioService() *audio.Service { return d.audioService() }

// UseAudioBackend injects a custom audio.Backend (for tests or alternate platforms).
func (d *Dispatcher) UseAudioBackend(b audio.Backend) { d.audioService().SetBackend(b) }

// DictationConfig reads the active dictation settings from the store.
func (d *Dispatcher) DictationConfig(ctx context.Context) audio.DictationConfig {
	maxSec := 120
	if raw := d.settingText(ctx, domain.DictationMaxSecondsSetting); raw != "" {
		var n int
		if _, err := fmt.Sscan(raw, &n); err == nil && n > 0 {
			maxSec = n
		}
	}
	return audio.DictationConfig{
		Backend:    cmp.Or(d.settingText(ctx, domain.DictationBackendSetting), "auto"),
		Model:      cmp.Or(d.settingText(ctx, domain.DictationModelSetting), "base.en"),
		Language:   d.settingText(ctx, domain.DictationLanguageSetting),
		Prompt:     d.settingText(ctx, domain.DictationPromptSetting),
		MaxSeconds: maxSec,
	}
}

// AudioView collects a live snapshot of Now Playing apps, audio devices, volumes, and dictation readiness.
func (d *Dispatcher) AudioView(ctx context.Context) (domain.AudioView, error) {
	return d.audioService().Snapshot(ctx, d.DictationConfig(ctx))
}

// DictationCapability reports detected recording and STT capabilities for current settings.
func (d *Dispatcher) DictationCapability(ctx context.Context) domain.DictationCapability {
	return d.audioService().DetectDictation(d.DictationConfig(ctx))
}

// audioDirection parameterizes audio input vs output device, volume, and mute operations.
type audioDirection string

func resolveAudioDirection(kind string) audioDirection {
	if strings.EqualFold(strings.TrimSpace(kind), domain.AudioDeviceInput) {
		return audioDirection(domain.AudioDeviceInput)
	}
	return audioDirection(domain.AudioDeviceOutput)
}

func (dir audioDirection) kind() string { return string(dir) }

func (dir audioDirection) label() string {
	if dir == domain.AudioDeviceInput {
		return "Input"
	}
	return "Output"
}

func (dir audioDirection) devices(view domain.AudioView) []domain.AudioDevice {
	if dir == domain.AudioDeviceInput {
		return view.Inputs
	}
	return view.Outputs
}

func (dir audioDirection) volume(v domain.AudioVolume) int {
	if dir == domain.AudioDeviceInput {
		return v.InputVolume
	}
	return v.OutputVolume
}

func (dir audioDirection) muted(v domain.AudioVolume) bool {
	if dir == domain.AudioDeviceInput {
		return v.InputMuted
	}
	return v.OutputMuted
}

func (d *Dispatcher) dispatchAudio(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	svc := d.audioService()
	cfg := d.DictationConfig(ctx)

	switch actionID {
	case "audio.status":
		view, err := svc.Snapshot(ctx, cfg)
		if err != nil {
			return Result{}, err
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("Audio (%s): %d media · %d out · %d in", view.Platform, len(view.Media), len(view.Outputs), len(view.Inputs)),
			Data:     view,
			Warnings: view.Problems,
		}, nil

	case "audio.devices":
		view, err := svc.Snapshot(ctx, cfg)
		if err != nil {
			return Result{}, err
		}
		kind := cmp.Or(strings.ToLower(strArg(args, "kind")), "all")
		var devs []domain.AudioDevice
		if kind == domain.AudioDeviceOutput || kind == domain.AudioDeviceInput {
			devs = resolveAudioDirection(kind).devices(view)
		} else {
			devs = append(append([]domain.AudioDevice{}, view.Outputs...), view.Inputs...)
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("%d %s audio device(s)", len(devs), kind),
			Data:     domain.AudioDeviceList{Kind: kind, Devices: devs},
			Warnings: view.Problems,
		}, nil

	case "audio.set_output", "audio.set_input":
		dir := resolveAudioDirection(strings.TrimPrefix(actionID, "audio.set_"))
		dev := strArg(args, "device")
		if dev == "" {
			return Result{}, errors.New("device is required")
		}
		if err := svc.SetDefaultDevice(ctx, dir.kind(), dev); err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: dir.label() + " device -> " + dev, Done: map[string]any{"kind": dir.kind(), "device": dev}}, nil

	case "audio.volume":
		dir := resolveAudioDirection(strArg(args, "kind"))
		_, hasLevel := args["level"]
		_, hasDelta := args["delta"]
		if !hasLevel && !hasDelta {
			return Result{}, errors.New("provide --level (0-100) or --delta (e.g. 5 or -5)")
		}
		target := intArg(args, "level")
		if !hasLevel && hasDelta {
			view, err := svc.Snapshot(ctx, cfg)
			if err != nil {
				return Result{}, err
			}
			target = dir.volume(view.Volume) + intArg(args, "delta")
		}
		vol, err := svc.SetVolume(ctx, dir.kind(), max(0, min(100, target)))
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%s volume -> %d%%", dir.label(), dir.volume(vol)), Data: vol}, nil

	case "audio.mute":
		dir := resolveAudioDirection(strArg(args, "kind"))
		var (
			vol domain.AudioVolume
			err error
		)
		switch strings.ToLower(strArg(args, "state")) {
		case "on":
			vol, err = svc.SetMute(ctx, dir.kind(), true)
		case "off":
			vol, err = svc.SetMute(ctx, dir.kind(), false)
		default:
			vol, err = svc.ToggleMute(ctx, dir.kind())
		}
		if err != nil {
			return Result{}, err
		}
		word := "unmuted"
		if dir.muted(vol) {
			word = "muted"
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%s %s", dir.label(), word), Data: vol}, nil

	case "media.list":
		view, err := svc.Snapshot(ctx, cfg)
		if err != nil {
			return Result{}, err
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("%d media app(s)", len(view.Media)),
			Data:     domain.MediaAppList{Apps: view.Media},
			Warnings: view.Problems,
		}, nil

	case "media.control":
		op := cmp.Or(strings.ToLower(strArg(args, "action")), domain.MediaOpPlayPause)
		app := strArg(args, "app")
		msg, err := svc.MediaControl(ctx, app, op)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: msg, Done: map[string]any{"app": app, "action": op}}, nil

	case "dictation.open":
		return Result{
			ActionID: actionID,
			Message:  "Dictation modal requires an active Mabuchii TUI; showing local dictation backend status",
			Data:     svc.DetectDictation(cfg),
		}, nil

	case "dictation.status":
		cap := svc.DetectDictation(cfg)
		msg := "Dictation ready"
		if !cap.Available {
			msg = "Dictation needs setup"
		}
		return Result{ActionID: actionID, Message: msg, Data: cap}, nil

	case "dictation.save":
		return d.dispatchDictationSave(ctx, actionID, args)
	case "dictation.route":
		return d.dispatchDictationRoute(ctx, actionID, args)
	case "dictation.transcribe", "file.transcribe":
		return d.dispatchDictationTranscribe(ctx, actionID, args)
	case "prompt.send":
		return d.dispatchPromptSend(ctx, actionID, args)
	}
	return Result{}, fmt.Errorf("unknown audio action %q", actionID)
}

func (d *Dispatcher) dispatchDictationSave(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	transcript := strings.TrimSpace(strArg(args, "transcript"))
	if transcript == "" {
		return Result{}, errors.New("transcript is required")
	}
	route := domain.NormalizeDictationRoute(strArg(args, "route"))
	status := domain.DictationReady
	if route == domain.DictationRouteFocused || route == domain.DictationRoutePane {
		status = domain.DictationRouted
	}
	props := map[string]any{
		"title":      cmp.Or(strings.TrimSpace(strArg(args, "title")), domain.DictationTitle(transcript)),
		"transcript": transcript,
		"status":     status,
		"route":      route,
		"backend":    cmp.Or(strArg(args, "backend"), "manual"),
	}
	copyNonEmptyArgs(props, args, "targetLabel", "taskId", "projectId", "device", "audioPath")
	if v := strArg(args, "paneId"); v != "" {
		props["targetPaneId"] = v
	}
	if v := intArg(args, "durationSec"); v > 0 {
		props["durationSec"] = v
	}
	rec, err := d.store.Create(ctx, domain.DictationKind, "", props)
	if err != nil {
		return Result{}, err
	}
	for _, rel := range [][3]string{{"paneId", "routed_to", "pane"}, {"taskId", "belongs_to", "task"}, {"projectId", "belongs_to", "project"}} {
		if id := strArg(args, rel[0]); id != "" {
			_, _ = d.store.Relate(ctx, rec.Ref(), rel[1], domain.Ref{Kind: rel[2], ID: id}, nil)
		}
	}
	if settingBool(ctx, d.store, domain.DictationSaveAsPromptSetting, true) {
		rec = redispatch.MirrorDictation(ctx, d.store, rec, transcript, strArg(args, "projectId"))
	}
	return Result{ActionID: actionID, Message: "Saved dictation: " + rec.Title(), Data: rec, Done: rec}, nil
}

func (d *Dispatcher) dispatchPromptSend(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	src, text, label, err := redispatch.ResolvePromptSource(ctx, d.store, strArg(args, "id"), strArg(args, "dictationId"), strArg(args, "text"))
	if err != nil {
		return Result{}, err
	}
	d.Registers().Store(domain.RegUnnamed, domain.RegisterEntry{Kind: domain.RegisterText, Text: text, Label: label})
	target := strings.ToLower(cmp.Or(strArg(args, "target"), "auto"))
	paneID := strArg(args, "paneId")
	if target == "auto" && paneID == "" {
		paneID = d.currentStorePaneID(ctx)
	}
	if target == "pane" || (target == "auto" && paneID != "") {
		if paneID = cmp.Or(paneID, d.currentStorePaneID(ctx)); paneID == "" {
			return Result{}, errors.New("paneId is required when target is pane")
		}
		res, err := d.Execute(ctx, "pane.send", map[string]any{"id": paneID, "text": text, "submit": boolArg(args, "submit", true)})
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: "Sent " + label + " to pane " + d.paneName(ctx, paneID), Done: map[string]any{"target": "pane", "paneId": paneID, "source": src.Ref().String(), "text": text, "send": res.Data}}, nil
	}
	if target == "focused" {
		if res, handled, err := d.askWindow(ctx, "ui.dictation.insert_focused", map[string]any{"text": text, "id": src.ID}); handled || err != nil {
			return res, err
		}
		return Result{ActionID: actionID, Message: "No textbox focused; stored in unnamed register: " + label, Done: map[string]any{"target": "register", "source": src.Ref().String(), "text": text}}, nil
	}
	if target == "clipboard" || target == "auto" {
		copyClipboardAsync(text)
	}
	if target == "clipboard" {
		return Result{ActionID: actionID, Message: "Copied to clipboard: " + label, Done: map[string]any{"target": "clipboard", "source": src.Ref().String(), "text": text}}, nil
	}
	if target == "auto" {
		return Result{ActionID: actionID, Message: "No pane is active; copied to clipboard & register: " + label, Done: map[string]any{"target": "clipboard", "source": src.Ref().String(), "text": text}}, nil
	}
	return Result{ActionID: actionID, Message: "Stored in register: " + label, Done: map[string]any{"target": "register", "source": src.Ref().String(), "text": text}}, nil
}

func (d *Dispatcher) dispatchDictationRoute(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	var rec domain.Record
	transcript := strings.TrimSpace(strArg(args, "transcript"))
	if id := strArg(args, "id"); id != "" {
		found, err := d.store.Get(ctx, domain.Ref{Kind: domain.DictationKind, ID: id})
		if err != nil {
			return Result{}, err
		}
		rec = found
		transcript = cmp.Or(transcript, strings.TrimSpace(cmp.Or(found.StringProp("transcript"), found.Title())))
	}
	if transcript == "" {
		return Result{}, errors.New("provide --id of a saved dictation or --transcript text")
	}

	switch strings.ToLower(cmp.Or(strArg(args, "route"), domain.DictationRouteBank)) {
	case "clipboard":
		copyClipboardAsync(transcript)
		return Result{ActionID: actionID, Message: "Copied dictation to clipboard", Done: map[string]any{"route": "clipboard", "transcript": transcript}}, nil

	case domain.DictationRoutePane:
		paneID := cmp.Or(strArg(args, "paneId"), d.currentStorePaneID(ctx))
		if paneID == "" {
			return Result{}, errors.New("paneId is required when routing dictation to a pane")
		}
		res, err := d.Execute(ctx, "pane.send", map[string]any{"id": paneID, "text": transcript})
		if err != nil {
			return Result{}, err
		}
		label := paneID
		if pane, err := d.store.Get(ctx, domain.Ref{Kind: "pane", ID: paneID}); err == nil {
			label = cmp.Or(pane.Title(), paneID)
		}
		if !rec.Ref().IsZero() {
			_, _ = d.patchWithRules(ctx, rec.Ref(), map[string]any{
				"status": domain.DictationRouted, "route": domain.DictationRoutePane,
				"targetPaneId": paneID, "targetLabel": label,
			})
			_, _ = d.store.Relate(ctx, rec.Ref(), "routed_to", domain.Ref{Kind: "pane", ID: paneID}, nil)
		}
		return Result{ActionID: actionID, Message: "Routed dictation to pane " + label, Done: res.Data}, nil

	case domain.DictationRouteFocused:
		if res, handled, err := d.askWindow(ctx, "ui.dictation.insert_focused", map[string]any{"text": transcript, "id": rec.ID}); handled || err != nil {
			return res, err
		}
		d.Registers().Store(domain.RegUnnamed, domain.RegisterEntry{Kind: domain.RegisterText, Text: transcript, Label: domain.DictationTitle(transcript)})
		return Result{ActionID: actionID, Message: "No TUI textbox focused; stored dictation in unnamed register", Done: map[string]any{"route": "register", "transcript": transcript}}, nil

	default:
		if rec.Ref().IsZero() {
			return d.dispatchDictationSave(ctx, actionID, map[string]any{"transcript": transcript, "route": domain.DictationRouteBank})
		}
		return Result{ActionID: actionID, Message: "Dictation kept in history bank: " + rec.Title(), Data: rec, Done: rec}, nil
	}
}

func (d *Dispatcher) dispatchDictationTranscribe(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	fileID := strArg(args, "fileId")
	if actionID == "file.transcribe" {
		fileID = strArg(args, "id")
	}
	path, file, err := d.speechSource(ctx, fileID, strArg(args, "path"))
	if err != nil {
		return Result{}, err
	}
	cfg := d.DictationConfig(ctx)
	cfg.Backend, cfg.Model = cmp.Or(strArg(args, "backend"), cfg.Backend), cmp.Or(strArg(args, "model"), cfg.Model)
	heard, remove, err := audio.SpeechFile(ctx, path)
	defer remove()
	if err != nil {
		return Result{}, err
	}
	transcript, backend, err := d.audioService().Transcribe(ctx, cfg, heard)
	if err != nil {
		return Result{}, err
	}
	if !boolArg(args, "save", true) || transcript == "" {
		return Result{ActionID: actionID, Message: fmt.Sprintf("Transcribed via %s (%d chars)", backend, len(transcript)), Data: map[string]any{"transcript": transcript, "backend": backend, "path": path}}, nil
	}
	if file.ID == "" && fileID != "" && fileID == domain.FileRecordID(path) {
		if file, err = d.trackFSPath(ctx, "file", path, false, false, strArg(args, "projectId"), ""); err != nil {
			return Result{}, err
		}
	}
	return d.saveTranscript(ctx, actionID, args, file, map[string]any{"transcript": transcript, "backend": backend, "audioPath": path, "route": domain.DictationRouteBank})
}

func (d *Dispatcher) speechSource(ctx context.Context, fileID, path string) (string, domain.Record, error) {
	ref := domain.Ref{Kind: "file", ID: cmp.Or(fileID, domain.FileRecordID(path))}
	if ref.ID == "" {
		return "", domain.Record{}, errors.New("path or a file record is required")
	}
	file, err := d.store.Get(ctx, ref)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return "", domain.Record{}, err
	}
	if path = domain.CleanFSPath(cmp.Or(strings.TrimSpace(path), file.StringProp("path"))); path == "" {
		return "", domain.Record{}, fmt.Errorf("the file %q is not tracked or has no path; give --path", fileID)
	}
	return path, file, nil
}

func (d *Dispatcher) saveTranscript(ctx context.Context, actionID string, args map[string]any, file domain.Record, props map[string]any) (Result, error) {
	pane := domain.Ref{Kind: "pane", ID: cmp.Or(strArg(args, "paneId"), d.currentStorePaneID(ctx))}
	props["taskId"], props["projectId"] = strArg(args, "taskId"), cmp.Or(strArg(args, "projectId"), file.StringProp("projectId"))
	if props["taskId"] == "" && pane.ID != "" {
		if rec, err := d.store.Get(ctx, pane); err == nil {
			props["taskId"] = rec.StringProp("taskId")
		}
	}
	res, err := d.dispatchDictationSave(ctx, actionID, props)
	rec, saved := res.Data.(domain.Record)
	if err != nil || !saved {
		return res, err
	}
	if file.ID != "" {
		if _, err := d.store.Relate(ctx, rec.Ref(), "transcribes", file.Ref(), nil); err != nil {
			return res, err
		}
	}
	if pane.ID != "" {
		if _, err := d.store.Relate(ctx, rec.Ref(), "made_in", pane, nil); err != nil {
			return res, err
		}
		d.relatePaneArtifact(ctx, pane.ID, rec.Ref())
	}
	return res, nil
}
