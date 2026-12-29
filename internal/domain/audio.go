package domain

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"ofam.dev/o-hostkit/audio"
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
	DictationSaveAsPromptSetting = "audio.save_dictations_as_prompts"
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

// Device kinds.
const (
	AudioDeviceOutput = audio.DeviceOutput
	AudioDeviceInput  = audio.DeviceInput
)

// Media playback states and control verbs.
const (
	MediaStatePlaying = audio.MediaStatePlaying
	MediaStatePaused  = audio.MediaStatePaused
	MediaStateStopped = audio.MediaStateStopped
	MediaStateRunning = audio.MediaStateRunning

	MediaOpPlayPause = audio.MediaOpPlayPause
	MediaOpPlay      = audio.MediaOpPlay
	MediaOpPause     = audio.MediaOpPause
	MediaOpNext      = audio.MediaOpNext
	MediaOpPrev      = audio.MediaOpPrev
	MediaOpStop      = audio.MediaOpStop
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

// Pure audio/media/dictation value types aliased from ofam.dev/o-hostkit/audio.
type (
	MediaApp            = audio.MediaApp
	AudioDevice         = audio.AudioDevice
	AudioVolume         = audio.AudioVolume
	DictationCapability = audio.DictationCapability
	AudioView           = audio.AudioView
)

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

// PromptText extracts the sendable text of a saved prompt or dictation record.
func PromptText(rec Record) string {
	if rec.Kind == DictationKind {
		return cmp.Or(strings.TrimSpace(rec.StringProp("transcript")), strings.TrimSpace(rec.StringProp("body")), rec.Title())
	}
	return cmp.Or(strings.TrimSpace(rec.StringProp("body")), strings.TrimSpace(rec.StringProp("prompt")), strings.TrimSpace(rec.StringProp("transcript")), rec.Title())
}

// IsDictationPrompt reports whether a record is a dictation or a prompt sourced from a dictation.
func IsDictationPrompt(rec Record) bool {
	if rec.Kind == DictationKind {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(rec.StringProp("source")), "dictation") ||
		strings.TrimSpace(rec.StringProp("dictationId")) != "" ||
		rec.HasTag("dictation")
}
