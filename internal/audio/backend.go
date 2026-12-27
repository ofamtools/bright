package audio

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"bright/internal/domain"
)

// DictationConfig carries user settings for speech-to-text transcription.
type DictationConfig struct {
	Backend    string
	Model      string
	Language   string
	Prompt     string
	MaxSeconds int
}

// Backend abstracts OS-specific audio devices, volume/mute, Now Playing media apps,
// and microphone capture so macOS works natively while Linux/tests stay clean.
type Backend interface {
	Snapshot(ctx context.Context, cfg DictationConfig) (domain.AudioView, error)
	MediaControl(ctx context.Context, app, op string) (string, error)
	SetDefaultDevice(ctx context.Context, kind, name string) error
	SetVolume(ctx context.Context, kind string, level int) (domain.AudioVolume, error)
	SetMute(ctx context.Context, kind string, muted bool) (domain.AudioVolume, error)
	ToggleMute(ctx context.Context, kind string) (domain.AudioVolume, error)
	DetectDictation(cfg DictationConfig) domain.DictationCapability
	StartRecording(ctx context.Context, device, wavPath string) (*Recorder, error)
	Transcribe(ctx context.Context, cfg DictationConfig, wavPath string) (transcript, backend string, err error)
}

// Recorder manages a single active microphone capture subprocess.
// Strictly encapsulated: zero exported fields.
type Recorder struct {
	mu        sync.Mutex
	cmd       *exec.Cmd
	stdin     io.WriteCloser
	tool      string
	device    string
	wavPath   string
	startedAt time.Time
	stopped   bool
	doneCh    chan error
}

func newRecorder(cmd *exec.Cmd, stdin io.WriteCloser, tool, device, wavPath string) (*Recorder, error) {
	if err := cmd.Start(); err != nil {
		if stdin != nil {
			_ = stdin.Close()
		}
		return nil, err
	}
	r := &Recorder{
		cmd:       cmd,
		stdin:     stdin,
		tool:      tool,
		device:    device,
		wavPath:   wavPath,
		startedAt: time.Now(),
		doneCh:    make(chan error, 1),
	}
	go func() {
		r.doneCh <- cmd.Wait()
	}()
	return r, nil
}

// StartedAt returns when recording began.
func (r *Recorder) StartedAt() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.startedAt
}

// Device returns the input device label used for this recording.
func (r *Recorder) Device() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.device
}

// WAVPath returns the destination WAV file path.
func (r *Recorder) WAVPath() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.wavPath
}

// Stop gracefully finalizes the recording so the WAV header is flushed cleanly.
func (r *Recorder) Stop() (string, int, error) {
	r.mu.Lock()
	if r.stopped {
		wav := r.wavPath
		dur := max(1, int(time.Since(r.startedAt).Seconds()))
		r.mu.Unlock()
		return wav, dur, nil
	}
	r.stopped = true
	stdin := r.stdin
	cmd := r.cmd
	tool := r.tool
	wav := r.wavPath
	dur := max(1, int(time.Since(r.startedAt).Seconds()))
	doneCh := r.doneCh
	r.mu.Unlock()

	if tool == "ffmpeg" && stdin != nil {
		_, _ = io.WriteString(stdin, "q\n")
		_ = stdin.Close()
	} else if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Signal(syscall.SIGINT)
	}

	select {
	case <-doneCh:
	case <-time.After(3 * time.Second):
		if cmd != nil && cmd.Process != nil {
			_ = cmd.Process.Signal(syscall.SIGINT)
		}
		select {
		case <-doneCh:
		case <-time.After(2 * time.Second):
			if cmd != nil && cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			<-doneCh
		}
	}

	info, err := os.Stat(wav)
	if err != nil || info.Size() < 128 {
		return wav, dur, fmt.Errorf("recording produced no usable audio (%v)", err)
	}
	return wav, dur, nil
}

// Cancel aborts recording immediately and removes the temporary audio file.
func (r *Recorder) Cancel() {
	if r == nil {
		return
	}
	r.mu.Lock()
	if r.stopped {
		wav := r.wavPath
		r.mu.Unlock()
		_ = os.Remove(wav)
		return
	}
	r.stopped = true
	cmd := r.cmd
	stdin := r.stdin
	wav := r.wavPath
	doneCh := r.doneCh
	r.mu.Unlock()

	if stdin != nil {
		_ = stdin.Close()
	}
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	select {
	case <-doneCh:
	case <-time.After(time.Second):
	}
	_ = os.Remove(wav)
}

// Service coordinates the audio backend and active dictation recording lifecycle.
// Strictly encapsulated: zero exported fields.
type Service struct {
	mu       sync.Mutex
	backend  Backend
	rec      *Recorder
	starting bool // a recorder is being started, outside the lock
	audioDir string
}

// NewService creates a Service backed by the platform-native Backend.
func NewService(audioDir string) *Service {
	return &Service{
		backend:  newPlatformBackend(),
		audioDir: audioDir,
	}
}

// NewServiceWithBackend creates a Service using an explicit Backend (e.g. for tests).
func NewServiceWithBackend(b Backend, audioDir string) *Service {
	if b == nil {
		b = newPlatformBackend()
	}
	return &Service{backend: b, audioDir: audioDir}
}

func (s *Service) getBackend() Backend {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.backend == nil {
		s.backend = newPlatformBackend()
	}
	return s.backend
}

// SetBackend swaps the underlying audio backend.
func (s *Service) SetBackend(b Backend) {
	if b == nil {
		return
	}
	s.mu.Lock()
	s.backend = b
	s.mu.Unlock()
}

func (s *Service) Snapshot(ctx context.Context, cfg DictationConfig) (domain.AudioView, error) {
	return s.getBackend().Snapshot(ctx, cfg)
}

func (s *Service) MediaControl(ctx context.Context, app, op string) (string, error) {
	return s.getBackend().MediaControl(ctx, app, op)
}

func (s *Service) SetDefaultDevice(ctx context.Context, kind, name string) error {
	return s.getBackend().SetDefaultDevice(ctx, kind, name)
}

func (s *Service) SetVolume(ctx context.Context, kind string, level int) (domain.AudioVolume, error) {
	level = max(0, min(100, level))
	return s.getBackend().SetVolume(ctx, kind, level)
}

func (s *Service) SetMute(ctx context.Context, kind string, muted bool) (domain.AudioVolume, error) {
	return s.getBackend().SetMute(ctx, kind, muted)
}

func (s *Service) ToggleMute(ctx context.Context, kind string) (domain.AudioVolume, error) {
	return s.getBackend().ToggleMute(ctx, kind)
}

func (s *Service) DetectDictation(cfg DictationConfig) domain.DictationCapability {
	return s.getBackend().DetectDictation(cfg)
}

// IsRecording reports whether a dictation capture is currently active.
func (s *Service) IsRecording() (bool, time.Time, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rec == nil {
		return false, time.Time{}, ""
	}
	return true, s.rec.StartedAt(), s.rec.Device()
}

// StartRecording begins capturing audio into a timestamped WAV file under audioDir.
func (s *Service) StartRecording(ctx context.Context, device string) (wavPath string, startedAt time.Time, err error) {
	s.mu.Lock()
	if s.rec != nil || s.starting {
		s.mu.Unlock()
		return "", time.Time{}, errors.New("dictation recording is already in progress")
	}
	dir := s.audioDir
	b := s.backend
	if b == nil {
		b = newPlatformBackend()
		s.backend = b
	}
	s.starting = true
	s.mu.Unlock()
	var rec *Recorder
	defer func() {
		s.mu.Lock()
		s.rec, s.starting = rec, false
		s.mu.Unlock()
	}()

	if dir == "" {
		dir = filepath.Join(os.TempDir(), "bright-dictations")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", time.Time{}, err
	}
	wavPath = filepath.Join(dir, fmt.Sprintf("dictation-%s.wav", time.Now().Format("20060102-150405.000")))
	rec, err = b.StartRecording(ctx, device, wavPath)
	if err != nil {
		return "", time.Time{}, err
	}
	return wavPath, rec.StartedAt(), nil
}

// TakeRecording hands over the active recording, to be stopped by the caller: finalizing takes
// a moment, and a new recording can start meanwhile. It is nil when nothing records.
func (s *Service) TakeRecording() *Recorder {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec := s.rec
	s.rec = nil
	return rec
}

// CancelRecording aborts any active recording cleanly.
func (s *Service) CancelRecording() {
	if rec := s.TakeRecording(); rec != nil {
		rec.Cancel()
	}
}

// Transcribe runs STT over an existing WAV/audio file.
func (s *Service) Transcribe(ctx context.Context, cfg DictationConfig, wavPath string) (string, string, error) {
	return s.getBackend().Transcribe(ctx, cfg, wavPath)
}

func normalizeTransport(raw string) string {
	s := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(raw)), "coreaudio_device_type_")
	switch s {
	case "builtin":
		return "built-in"
	case "usb":
		return "USB"
	case "hdmi":
		return "HDMI"
	case "bluetooth", "bluetoothle":
		return "Bluetooth"
	case "airplay":
		return "AirPlay"
	case "virtual", "aggregate":
		return "virtual"
	case "displayport":
		return "DisplayPort"
	case "":
		return ""
	default:
		return s
	}
}

func platformName() string { return runtime.GOOS }
