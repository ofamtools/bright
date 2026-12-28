package domain

import (
	"cmp"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// Settings of the Audio/Media Control Center page and Phase-1 Dictation.
const (
	AudioPageSetting             = "ui.audio_page"
	AudioPollSecondsSetting      = "audio.poll_seconds"
	AudioVolumeStepSetting       = "audio.volume_step"
	DictationBackendSetting      = "audio.dictation_backend"
	DictationModelSetting        = "audio.dictation_model"
	DictationLanguageSetting     = "audio.dictation_language"
	DictationDefaultRouteSetting = "audio.dictation_default_route"
	DictationPromptSetting       = "audio.dictation_prompt"
	DictationMaxSecondsSetting   = "audio.dictation_max_seconds"
)

// DictationKind is the first-class noun for persisted dictation history/bank records.
const DictationKind = "dictation"

// Sections of the Audio/Media Control Center page.
const (
	AudioPartMedia  = "media"
	AudioPartOutput = "output"
	AudioPartInput  = "input"
	AudioPartBank   = "bank"
)

// Kinds of files that hold speech.
const (
	MediaFileAudio = "audio"
	MediaFileVideo = "video"
)

var mediaFileKinds = map[string]string{
	".mp3": MediaFileAudio, ".wav": MediaFileAudio, ".m4a": MediaFileAudio, ".aac": MediaFileAudio,
	".ogg": MediaFileAudio, ".opus": MediaFileAudio, ".flac": MediaFileAudio,
	".mp4": MediaFileVideo, ".mov": MediaFileVideo, ".webm": MediaFileVideo, ".mkv": MediaFileVideo,
}

// MediaFileKind says by its extension if a file is audio or video; "" is neither.
func MediaFileKind(path string) string { return mediaFileKinds[strings.ToLower(filepath.Ext(path))] }

// NeedsSpeechExtract says if the sound of a file is best written as WAV before it is transcribed:
// video, and audio that not every speech backend reads.
func NeedsSpeechExtract(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".wav", ".mp3", ".flac", ".ogg":
		return false
	}
	return MediaFileKind(path) != ""
}

// Device kinds.
const (
	AudioDeviceOutput = "output"
	AudioDeviceInput  = "input"
)

// Media playback states and control verbs.
const (
	MediaStatePlaying = "playing"
	MediaStatePaused  = "paused"
	MediaStateStopped = "stopped"
	MediaStateRunning = "running"

	MediaOpPlayPause = "play_pause"
	MediaOpPlay      = "play"
	MediaOpPause     = "pause"
	MediaOpNext      = "next"
	MediaOpPrev      = "prev"
	MediaOpStop      = "stop"
)

// Dictation routing destinations.
const (
	DictationRouteFocused = "focused"
	DictationRoutePane    = "pane"
	DictationRouteBank    = "bank"
)

// Dictation lifecycle states.
const (
	DictationIdle         = "idle"
	DictationRecording    = "recording"
	DictationTranscribing = "transcribing"
	DictationReady        = "ready"
	DictationRouted       = "routed"
	DictationFailed       = "failed"
)

// MediaApp represents a running media player or Now Playing source.
type MediaApp struct {
	ID           string  `json:"id"`
	App          string  `json:"app"`
	State        string  `json:"state"` // playing, paused, stopped, running
	Title        string  `json:"title,omitempty"`
	Artist       string  `json:"artist,omitempty"`
	Album        string  `json:"album,omitempty"`
	PositionSec  float64 `json:"positionSec,omitempty"`
	DurationSec  float64 `json:"durationSec,omitempty"`
	Controllable bool    `json:"controllable"`
	Source       string  `json:"source,omitempty"` // media-control, nowplaying-cli, applescript, running-app, playerctl
}

// TrackLabel formats the media item's track and artist concisely.
func (m MediaApp) TrackLabel() string {
	switch {
	case m.Title != "" && m.Artist != "":
		return m.Title + " — " + m.Artist
	case m.Title != "":
		return m.Title
	case m.Artist != "":
		return m.Artist
	default:
		return "No track metadata"
	}
}

// AudioDevice represents one output or input audio hardware/virtual device.
type AudioDevice struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Kind         string `json:"kind"` // output or input
	Default      bool   `json:"default"`
	Manufacturer string `json:"manufacturer,omitempty"`
	Transport    string `json:"transport,omitempty"`
	SampleRate   int    `json:"sampleRate,omitempty"`
	Channels     int    `json:"channels,omitempty"`
	AVIndex      int    `json:"avIndex"` // AVFoundation index for ffmpeg, -1 when unknown
}

// AudioVolume holds current system output and input levels and mute states.
type AudioVolume struct {
	OutputVolume int  `json:"outputVolume"`
	OutputMuted  bool `json:"outputMuted"`
	InputVolume  int  `json:"inputVolume"`
	InputMuted   bool `json:"inputMuted"`
	AlertVolume  int  `json:"alertVolume,omitempty"`
	Known        bool `json:"known"`
}

// DictationCapability describes detected local/API audio recording and speech-to-text tools.
type DictationCapability struct {
	Platform     string `json:"platform"`
	Recorder     string `json:"recorder,omitempty"` // ffmpeg, rec, sox
	RecorderPath string `json:"recorderPath,omitempty"`
	STTBackend   string `json:"sttBackend,omitempty"` // whisper, whisper-cli, mlx_whisper, elevenlabs, openai
	STTPath      string `json:"sttPath,omitempty"`
	Model        string `json:"model,omitempty"`
	Available    bool   `json:"available"`
	SetupHint    string `json:"setupHint,omitempty"`
}

// AudioView is a live snapshot of Now Playing apps, audio devices, volumes, and dictation status.
type AudioView struct {
	Platform  string              `json:"platform"`
	Media     []MediaApp          `json:"media"`
	Outputs   []AudioDevice       `json:"outputs"`
	Inputs    []AudioDevice       `json:"inputs"`
	Volume    AudioVolume         `json:"volume"`
	Dictation DictationCapability `json:"dictation"`
	Problems  []string            `json:"problems,omitempty"`
	At        time.Time           `json:"at,omitzero"`
}

// DefaultOutput returns the active output device, if known.
func (v AudioView) DefaultOutput() (AudioDevice, bool) {
	for _, d := range v.Outputs {
		if d.Default {
			return d, true
		}
	}
	if len(v.Outputs) > 0 {
		return v.Outputs[0], true
	}
	return AudioDevice{}, false
}

// DefaultInput returns the active input device, if known.
func (v AudioView) DefaultInput() (AudioDevice, bool) {
	for _, d := range v.Inputs {
		if d.Default {
			return d, true
		}
	}
	if len(v.Inputs) > 0 {
		return v.Inputs[0], true
	}
	return AudioDevice{}, false
}

// Table renders AudioView cleanly for CLI output.
func (v AudioView) Table() string {
	var b strings.Builder
	fmt.Fprintf(&b, "AUDIO & MEDIA (%s)\n", cmp.Or(v.Platform, "unknown"))
	if v.Volume.Known {
		outMute := "on"
		if v.Volume.OutputMuted {
			outMute = "muted"
		}
		inMute := "on"
		if v.Volume.InputMuted {
			inMute = "muted"
		}
		fmt.Fprintf(&b, "  Output volume: %3d%% (%s)   Input volume: %3d%% (%s)\n",
			v.Volume.OutputVolume, outMute, v.Volume.InputVolume, inMute)
	}
	fmt.Fprintf(&b, "\nNOW PLAYING (%d)\n", len(v.Media))
	if len(v.Media) == 0 {
		fmt.Fprintln(&b, "  (no active media apps)")
	}
	for _, m := range v.Media {
		fmt.Fprintf(&b, "  %-16s %-9s %s\n", m.App, m.State, m.TrackLabel())
	}
	fmt.Fprintf(&b, "\nOUTPUT DEVICES (%d)\n", len(v.Outputs))
	for _, d := range v.Outputs {
		mark := " "
		if d.Default {
			mark = "*"
		}
		fmt.Fprintf(&b, "  %s %-30s %-10s %dch %dHz\n", mark, d.Name, cmp.Or(d.Transport, "-"), d.Channels, d.SampleRate)
	}
	fmt.Fprintf(&b, "\nINPUT DEVICES (%d)\n", len(v.Inputs))
	for _, d := range v.Inputs {
		mark := " "
		if d.Default {
			mark = "*"
		}
		fmt.Fprintf(&b, "  %s %-30s %-10s %dch %dHz\n", mark, d.Name, cmp.Or(d.Transport, "-"), d.Channels, d.SampleRate)
	}
	fmt.Fprintf(&b, "\nDICTATION\n")
	if v.Dictation.Available {
		fmt.Fprintf(&b, "  Ready: recorder=%s stt=%s model=%s\n", v.Dictation.Recorder, v.Dictation.STTBackend, cmp.Or(v.Dictation.Model, "default"))
	} else {
		fmt.Fprintf(&b, "  Setup needed: %s\n", cmp.Or(v.Dictation.SetupHint, "no recorder or STT backend detected"))
	}
	return strings.TrimRight(b.String(), "\n")
}

// AudioDeviceList formats a filtered device slice on the CLI.
type AudioDeviceList struct {
	Kind    string        `json:"kind"`
	Devices []AudioDevice `json:"devices"`
}

func (l AudioDeviceList) Table() string {
	var b strings.Builder
	for _, d := range l.Devices {
		mark := " "
		if d.Default {
			mark = "*"
		}
		fmt.Fprintf(&b, "%s %-7s %-30s %-10s %dch %dHz\n", mark, d.Kind, d.Name, cmp.Or(d.Transport, "-"), d.Channels, d.SampleRate)
	}
	if len(l.Devices) == 0 {
		return "(no audio devices found)"
	}
	return strings.TrimRight(b.String(), "\n")
}

// MediaAppList formats media apps on the CLI.
type MediaAppList struct {
	Apps []MediaApp `json:"apps"`
}

func (l MediaAppList) Table() string {
	if len(l.Apps) == 0 {
		return "(no active media apps)"
	}
	var b strings.Builder
	for _, m := range l.Apps {
		fmt.Fprintf(&b, "%-18s %-9s %s\n", m.App, m.State, m.TrackLabel())
	}
	return strings.TrimRight(b.String(), "\n")
}

// DictationSession represents the live state of an interactive dictation flow.
type DictationSession struct {
	State        string              `json:"state"` // idle, recording, transcribing, ready, failed
	Device       string              `json:"device,omitempty"`
	Route        string              `json:"route"` // focused, pane, bank
	HasFocused   bool                `json:"hasFocused"`
	TargetLabel  string              `json:"targetLabel,omitempty"`
	TargetPaneID string              `json:"targetPaneId,omitempty"`
	TargetPane   string              `json:"targetPane,omitempty"`
	StartedAt    time.Time           `json:"startedAt,omitzero"`
	DurationSec  int                 `json:"durationSec,omitempty"`
	Transcript   string              `json:"transcript,omitempty"`
	AudioPath    string              `json:"audioPath,omitempty"`
	Backend      string              `json:"backend,omitempty"`
	RecordID     string              `json:"recordId,omitempty"`
	Error        string              `json:"error,omitempty"`
	Capability   DictationCapability `json:"capability"`
}

// Table formats DictationCapability cleanly on CLI.
func (c DictationCapability) Table() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Platform: %s\n", cmp.Or(c.Platform, "unknown"))
	fmt.Fprintf(&b, "Recorder: %s (%s)\n", cmp.Or(c.Recorder, "missing"), cmp.Or(c.RecorderPath, "-"))
	fmt.Fprintf(&b, "STT:      %s (%s)\n", cmp.Or(c.STTBackend, "missing"), cmp.Or(c.STTPath, "-"))
	if c.Model != "" {
		fmt.Fprintf(&b, "Model:    %s\n", c.Model)
	}
	if c.Available {
		fmt.Fprintln(&b, "Status:   ready")
	} else {
		fmt.Fprintf(&b, "Status:   setup needed — %s\n", cmp.Or(c.SetupHint, "install ffmpeg + whisper"))
	}
	return strings.TrimRight(b.String(), "\n")
}

// DictationTitle derives a clean single-line scannable title from a transcript.
func DictationTitle(transcript string) string {
	s := strings.Join(strings.Fields(strings.TrimSpace(transcript)), " ")
	if s == "" {
		return "Untitled dictation"
	}
	runes := []rune(s)
	if len(runes) > 68 {
		return string(runes[:67]) + "…"
	}
	return s
}

// NormalizeDictationRoute ensures a valid route value, defaulting to bank.
func NormalizeDictationRoute(route string) string {
	switch strings.ToLower(strings.TrimSpace(route)) {
	case DictationRouteFocused:
		return DictationRouteFocused
	case DictationRoutePane:
		return DictationRoutePane
	case DictationRouteBank:
		return DictationRouteBank
	default:
		return DictationRouteBank
	}
}
