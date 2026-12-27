package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"bright/internal/audio"
	"bright/internal/domain"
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
			dir = filepath.Join(os.TempDir(), "bright-dictations")
		}
		d.audio = audio.NewService(dir)
	}
	return d.audio
}

// AudioService exposes the audio/dictation service to the TUI host.
func (d *Dispatcher) AudioService() *audio.Service { return d.audioService() }

// UseAudioBackend injects a custom audio.Backend (for tests or alternate platforms).
func (d *Dispatcher) UseAudioBackend(b audio.Backend) {
	d.audioService().SetBackend(b)
}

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

func (d *Dispatcher) dispatchAudio(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	svc := d.audioService()
	cfg := d.DictationConfig(ctx)

	switch actionID {
	case "audio.status":
		view, err := svc.Snapshot(ctx, cfg)
		if err != nil {
			return Result{}, err
		}
		msg := fmt.Sprintf("Audio (%s): %d media · %d out · %d in", view.Platform, len(view.Media), len(view.Outputs), len(view.Inputs))
		return Result{ActionID: actionID, Message: msg, Data: view, Warnings: view.Problems}, nil

	case "audio.devices":
		view, err := svc.Snapshot(ctx, cfg)
		if err != nil {
			return Result{}, err
		}
		kind := cmp.Or(strings.ToLower(strArg(args, "kind")), "all")
		var devs []domain.AudioDevice
		switch kind {
		case domain.AudioDeviceOutput:
			devs = view.Outputs
		case domain.AudioDeviceInput:
			devs = view.Inputs
		default:
			devs = append(append([]domain.AudioDevice{}, view.Outputs...), view.Inputs...)
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("%d %s audio device(s)", len(devs), kind),
			Data:     domain.AudioDeviceList{Kind: kind, Devices: devs},
			Warnings: view.Problems,
		}, nil

	case "audio.set_output":
		dev := strArg(args, "device")
		if dev == "" {
			return Result{}, errors.New("device is required")
		}
		if err := svc.SetDefaultDevice(ctx, domain.AudioDeviceOutput, dev); err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: "Output device -> " + dev, Done: map[string]any{"kind": "output", "device": dev}}, nil

	case "audio.set_input":
		dev := strArg(args, "device")
		if dev == "" {
			return Result{}, errors.New("device is required")
		}
		if err := svc.SetDefaultDevice(ctx, domain.AudioDeviceInput, dev); err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: "Input device -> " + dev, Done: map[string]any{"kind": "input", "device": dev}}, nil

	case "audio.volume":
		kind := cmp.Or(strings.ToLower(strArg(args, "kind")), domain.AudioDeviceOutput)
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
			base := view.Volume.OutputVolume
			if kind == domain.AudioDeviceInput {
				base = view.Volume.InputVolume
			}
			target = base + intArg(args, "delta")
		}
		target = max(0, min(100, target))
		vol, err := svc.SetVolume(ctx, kind, target)
		if err != nil {
			return Result{}, err
		}
		label := "Output"
		shown := vol.OutputVolume
		if kind == domain.AudioDeviceInput {
			label = "Input"
			shown = vol.InputVolume
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%s volume -> %d%%", label, shown), Data: vol}, nil

	case "audio.mute":
		kind := cmp.Or(strings.ToLower(strArg(args, "kind")), domain.AudioDeviceOutput)
		state := cmp.Or(strings.ToLower(strArg(args, "state")), "toggle")
		var (
			vol domain.AudioVolume
			err error
		)
		switch state {
		case "on":
			vol, err = svc.SetMute(ctx, kind, true)
		case "off":
			vol, err = svc.SetMute(ctx, kind, false)
		default:
			vol, err = svc.ToggleMute(ctx, kind)
		}
		if err != nil {
			return Result{}, err
		}
		muted := vol.OutputMuted
		label := "Output"
		if kind == domain.AudioDeviceInput {
			muted = vol.InputMuted
			label = "Input"
		}
		word := "unmuted"
		if muted {
			word = "muted"
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%s %s", label, word), Data: vol}, nil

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
		// Headless fallback (TUI calls are handled in audio_host.go via askWindow).
		cap := svc.DetectDictation(cfg)
		return Result{
			ActionID: actionID,
			Message:  "Dictation modal requires an active Bright TUI; showing local dictation backend status",
			Data:     cap,
		}, nil

	case "dictation.status":
		cap := svc.DetectDictation(cfg)
		msg := "Dictation ready"
		if !cap.Available {
			msg = "Dictation needs setup"
		}
		return Result{ActionID: actionID, Message: msg, Data: cap}, nil

	case "dictation.list":
		limit := cmp.Or(intArg(args, "limit"), 30)
		recs, err := d.store.List(ctx, domain.Query{
			Kind:   domain.DictationKind,
			Search: strArg(args, "search"),
			Limit:  limit,
		})
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%d saved dictation(s)", len(recs)), Data: recs}, nil

	case "dictation.save":
		return d.dispatchDictationSave(ctx, actionID, args)

	case "dictation.route":
		return d.dispatchDictationRoute(ctx, actionID, args)

	case "dictation.transcribe":
		return d.dispatchDictationTranscribe(ctx, actionID, args)
	}
	return Result{}, fmt.Errorf("unknown audio action %q", actionID)
}

func (d *Dispatcher) dispatchDictationSave(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	transcript := strings.TrimSpace(strArg(args, "transcript"))
	if transcript == "" {
		return Result{}, errors.New("transcript is required")
	}
	title := cmp.Or(strings.TrimSpace(strArg(args, "title")), domain.DictationTitle(transcript))
	route := domain.NormalizeDictationRoute(strArg(args, "route"))
	status := domain.DictationReady
	if route == domain.DictationRouteFocused || route == domain.DictationRoutePane {
		status = domain.DictationRouted
	}
	props := map[string]any{
		"title":      title,
		"transcript": transcript,
		"status":     status,
		"route":      route,
		"backend":    cmp.Or(strArg(args, "backend"), "manual"),
	}
	if v := strArg(args, "targetLabel"); v != "" {
		props["targetLabel"] = v
	}
	if v := strArg(args, "paneId"); v != "" {
		props["targetPaneId"] = v
	}
	if v := strArg(args, "taskId"); v != "" {
		props["taskId"] = v
	}
	if v := strArg(args, "projectId"); v != "" {
		props["projectId"] = v
	}
	if v := strArg(args, "device"); v != "" {
		props["device"] = v
	}
	if v := intArg(args, "durationSec"); v > 0 {
		props["durationSec"] = v
	}
	if v := strArg(args, "audioPath"); v != "" {
		props["audioPath"] = v
	}
	rec, err := d.store.Create(ctx, domain.DictationKind, "", props)
	if err != nil {
		return Result{}, err
	}
	if pid := strArg(args, "paneId"); pid != "" {
		_, _ = d.store.Relate(ctx, rec.Ref(), "routed_to", domain.Ref{Kind: "pane", ID: pid}, nil)
	}
	if tid := strArg(args, "taskId"); tid != "" {
		_, _ = d.store.Relate(ctx, rec.Ref(), "belongs_to", domain.Ref{Kind: "task", ID: tid}, nil)
	}
	if prj := strArg(args, "projectId"); prj != "" {
		_, _ = d.store.Relate(ctx, rec.Ref(), "belongs_to", domain.Ref{Kind: "project", ID: prj}, nil)
	}
	return Result{ActionID: actionID, Message: "Saved dictation: " + rec.Title(), Data: rec, Done: rec}, nil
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
		if transcript == "" {
			transcript = strings.TrimSpace(cmp.Or(found.StringProp("transcript"), found.Title()))
		}
	}
	if transcript == "" {
		return Result{}, errors.New("provide --id of a saved dictation or --transcript text")
	}

	route := strings.ToLower(cmp.Or(strArg(args, "route"), domain.DictationRouteBank))
	switch route {
	case "clipboard":
		copyClipboardAsync(transcript)
		return Result{ActionID: actionID, Message: "Copied dictation to clipboard", Done: map[string]any{"route": "clipboard", "transcript": transcript}}, nil

	case domain.DictationRoutePane:
		paneID := strArg(args, "paneId")
		if paneID == "" {
			paneID = d.currentStorePaneID(ctx)
		}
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
			_, _ = d.store.Patch(ctx, rec.Ref(), map[string]any{
				"status":       domain.DictationRouted,
				"route":        domain.DictationRoutePane,
				"targetPaneId": paneID,
				"targetLabel":  label,
			})
			_, _ = d.store.Relate(ctx, rec.Ref(), "routed_to", domain.Ref{Kind: "pane", ID: paneID}, nil)
		}
		return Result{ActionID: actionID, Message: "Routed dictation to pane " + label, Done: res.Data}, nil

	case domain.DictationRouteFocused:
		// If TUI is attached, forward to TUI focused target insertion; otherwise store in register + bank.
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
	path := strings.TrimSpace(strArg(args, "path"))
	if path == "" {
		return Result{}, errors.New("path is required")
	}
	cfg := d.DictationConfig(ctx)
	if v := strArg(args, "backend"); v != "" {
		cfg.Backend = v
	}
	if v := strArg(args, "model"); v != "" {
		cfg.Model = v
	}
	transcript, backend, err := d.audioService().Transcribe(ctx, cfg, path)
	if err != nil {
		return Result{}, err
	}
	if boolArg(args, "save", true) && transcript != "" {
		return d.dispatchDictationSave(ctx, actionID, map[string]any{
			"transcript": transcript,
			"backend":    backend,
			"audioPath":  path,
			"route":      domain.DictationRouteBank,
		})
	}
	return Result{
		ActionID: actionID,
		Message:  fmt.Sprintf("Transcribed via %s (%d chars)", backend, len(transcript)),
		Data:     map[string]any{"transcript": transcript, "backend": backend, "path": path},
	}, nil
}
