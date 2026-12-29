package page

import (
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// ShowAudio delivers a fresh snapshot of Now Playing apps, audio devices, volumes, and dictation readiness.
type ShowAudio struct {
	View domain.AudioView
	Err  error
}

// ShowAudioPart focuses a section of the Audio & Media Control Center: media, output, input, or bank.
type ShowAudioPart struct{ Part string }

// The shell tells the open Dictation modal only what changed. The transcript, the route and the
// record it came from belong to the modal: what the person typed or chose there stays.

// DictationProgress is a new state of the recording or the transcription. A zero StartedAt or
// an empty Device or AudioPath leaves the one shown.
type DictationProgress struct {
	State     string
	StartedAt time.Time
	Device    string
	AudioPath string
	Error     string
}

// DictationTranscribed is the text of a recording that was just transcribed.
type DictationTranscribed struct {
	Transcript  string
	Backend     string
	Device      string
	AudioPath   string
	DurationSec int
	RecordID    string
}

// DictationPaneChosen is the pane that the person picked to send the text to.
type DictationPaneChosen struct {
	PaneID string
	Title  string
}

// DictationLoaded loads an existing dictation transcript from the Dictation Bank into the modal.
type DictationLoaded struct {
	RecordID   string
	Title      string
	Transcript string
}

func (ShowAudio) intent()            {}
func (ShowAudioPart) intent()        {}
func (DictationProgress) intent()    {}
func (DictationTranscribed) intent() {}
func (DictationPaneChosen) intent()  {}
func (DictationLoaded) intent()      {}
