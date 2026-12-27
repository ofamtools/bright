//go:build !darwin

package audio

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"bright/internal/domain"
)

type genericBackend struct{}

func newPlatformBackend() Backend { return &genericBackend{} }

func (b *genericBackend) Snapshot(ctx context.Context, cfg DictationConfig) (domain.AudioView, error) {
	view := domain.AudioView{
		Platform:  runtime.GOOS,
		Dictation: b.DetectDictation(cfg),
		At:        time.Now(),
	}
	if runtime.GOOS == "linux" {
		if apps := b.linuxPlayerctl(ctx); len(apps) > 0 {
			view.Media = apps
		}
	}
	if len(view.Outputs) == 0 && len(view.Inputs) == 0 {
		view.Problems = append(view.Problems, fmt.Sprintf("audio device control is macOS-native (running on %s); dictation history bank and STT remain available", runtime.GOOS))
	}
	return view, nil
}

func (b *genericBackend) linuxPlayerctl(ctx context.Context) []domain.MediaApp {
	path, err := exec.LookPath("playerctl")
	if err != nil || path == "" {
		return nil
	}
	raw, err := runCommand(ctx, path, "-a", "metadata", "--format", "{{playerName}}\t{{status}}\t{{title}}\t{{artist}}\t{{album}}")
	if err != nil {
		return nil
	}
	var apps []domain.MediaApp
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		cols := strings.Split(line, "\t")
		if len(cols) < 5 || strings.TrimSpace(cols[0]) == "" {
			continue
		}
		state := strings.ToLower(strings.TrimSpace(cols[1]))
		if state != domain.MediaStatePlaying && state != domain.MediaStatePaused && state != domain.MediaStateStopped {
			state = domain.MediaStateRunning
		}
		apps = append(apps, domain.MediaApp{
			ID:           "playerctl:" + strings.ToLower(strings.TrimSpace(cols[0])),
			App:          strings.TrimSpace(cols[0]),
			State:        state,
			Title:        strings.TrimSpace(cols[2]),
			Artist:       strings.TrimSpace(cols[3]),
			Album:        strings.TrimSpace(cols[4]),
			Controllable: true,
			Source:       "playerctl",
		})
	}
	return apps
}

func (b *genericBackend) MediaControl(ctx context.Context, app, op string) (string, error) {
	if path, err := exec.LookPath("playerctl"); err == nil && path != "" {
		verb := map[string]string{
			domain.MediaOpPlayPause: "play-pause",
			domain.MediaOpPlay:      "play",
			domain.MediaOpPause:     "pause",
			domain.MediaOpNext:      "next",
			domain.MediaOpPrev:      "previous",
			domain.MediaOpStop:      "stop",
		}[strings.ToLower(strings.TrimSpace(op))]
		if verb == "" {
			return "", fmt.Errorf("unsupported media action %q", op)
		}
		args := []string{}
		if strings.TrimSpace(app) != "" {
			args = append(args, "-p", strings.TrimSpace(app))
		}
		args = append(args, verb)
		if out, err := runCommand(ctx, path, args...); err != nil {
			return "", fmt.Errorf("playerctl: %s (%w)", strings.TrimSpace(string(out)), err)
		}
		return fmt.Sprintf("Media %s via playerctl", op), nil
	}
	return "", fmt.Errorf("media playback control requires macOS or playerctl (running on %s)", runtime.GOOS)
}

func (b *genericBackend) SetDefaultDevice(context.Context, string, string) error {
	return fmt.Errorf("audio device switching requires macOS (running on %s)", runtime.GOOS)
}

func (b *genericBackend) SetVolume(context.Context, string, int) (domain.AudioVolume, error) {
	return domain.AudioVolume{}, fmt.Errorf("system volume control requires macOS (running on %s)", runtime.GOOS)
}

func (b *genericBackend) SetMute(context.Context, string, bool) (domain.AudioVolume, error) {
	return domain.AudioVolume{}, fmt.Errorf("system mute control requires macOS (running on %s)", runtime.GOOS)
}

func (b *genericBackend) ToggleMute(context.Context, string) (domain.AudioVolume, error) {
	return domain.AudioVolume{}, fmt.Errorf("system mute control requires macOS (running on %s)", runtime.GOOS)
}

func (b *genericBackend) DetectDictation(cfg DictationConfig) domain.DictationCapability {
	return detectDictationCapability(runtime.GOOS, cfg)
}

func (b *genericBackend) StartRecording(ctx context.Context, device, wavPath string) (*Recorder, error) {
	if path, err := exec.LookPath("rec"); err == nil && path != "" {
		cmd := startCommand(ctx, path, "-q", "-c", "1", "-r", "16000", wavPath)
		return newRecorder(cmd, nil, "rec", device, wavPath)
	}
	if path, err := exec.LookPath("ffmpeg"); err == nil && path != "" && runtime.GOOS == "linux" {
		cmd := startCommand(ctx, path, "-hide_banner", "-loglevel", "error", "-y", "-f", "pulse", "-i", "default", "-ac", "1", "-ar", "16000", wavPath)
		stdin, err := cmd.StdinPipe()
		if err != nil {
			return nil, err
		}
		return newRecorder(cmd, stdin, "ffmpeg", device, wavPath)
	}
	return nil, errors.New("no audio recorder found: install ffmpeg or sox")
}

func (b *genericBackend) Transcribe(ctx context.Context, cfg DictationConfig, wavPath string) (string, string, error) {
	return transcribeAudio(ctx, cfg, wavPath)
}
