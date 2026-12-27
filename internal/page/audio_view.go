package page

import "bright/internal/domain"

// ShowAudio delivers a fresh snapshot of Now Playing apps, audio devices, volumes, and dictation readiness.
type ShowAudio struct {
	View domain.AudioView
	Err  error
}

// ShowAudioPart focuses a section of the Audio & Media Control Center: media, output, input, or bank.
type ShowAudioPart struct{ Part string }

// ShowDictation updates the open Dictation modal with live recording/transcription status.
type ShowDictation struct{ Session domain.DictationSession }

// DictationLoaded loads an existing dictation transcript from the Dictation Bank into the modal.
type DictationLoaded struct {
	RecordID   string
	Title      string
	Transcript string
}

func (ShowAudio) intent()       {}
func (ShowAudioPart) intent()   {}
func (ShowDictation) intent()   {}
func (DictationLoaded) intent() {}
