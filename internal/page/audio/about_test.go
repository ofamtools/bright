package audio

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

func TestInspectorAcrossAudioTabsAndRail(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	snap := audioWorld{
		dictations: []domain.Record{
			{Kind: domain.DictationKind, ID: "dict-1", CreatedAt: now, Props: map[string]any{"title": "Standup notes", "transcript": "ship wave 4"}},
		},
	}

	p := Spec().New()
	p.Do(page.Settle{W: 120, H: 36}, snap)
	p.Do(page.ShowAudio{View: domain.AudioView{
		Platform: "darwin",
		Media: []domain.MediaApp{
			{ID: "spotify", App: "Spotify", State: domain.MediaStatePlaying, Title: "Track One", Artist: "Band", Controllable: true},
		},
		Outputs: []domain.AudioDevice{
			{ID: "out-1", Name: "Studio Display", Kind: domain.AudioDeviceOutput, Default: true, Transport: "usb", Channels: 2, SampleRate: 48000},
		},
		Inputs: []domain.AudioDevice{
			{ID: "in-1", Name: "Shure MV7", Kind: domain.AudioDeviceInput, Default: true, Transport: "usb", Channels: 1, SampleRate: 48000},
		},
		Volume: domain.AudioVolume{Known: true, OutputVolume: 65, InputVolume: 80},
		Dictation: domain.DictationCapability{
			Available: true, Recorder: "ffmpeg", STTBackend: "whisper.cpp", Model: "base.en",
		},
	}}, snap)

	// Media tab -> About card for focused player.
	f := p.Facts(snap)
	if f.HasFocused || f.About == nil || f.About.Title != "Spotify" || !strings.Contains(f.About.Line, "playing") {
		t.Fatalf("media tab Facts = HasFocused:%v About:%+v", f.HasFocused, f.About)
	}

	// Output tab -> About card for focused output device.
	p.Do(page.ShowAudioPart{Part: domain.AudioPartOutput}, snap)
	of := p.Facts(snap)
	if of.HasFocused || of.About == nil || of.About.Title != "Studio Display" {
		t.Fatalf("output tab Facts = HasFocused:%v About:%+v", of.HasFocused, of.About)
	}

	// Input tab -> About card with mic + STT model details.
	p.Do(page.ShowAudioPart{Part: domain.AudioPartInput}, snap)
	inf := p.Facts(snap)
	if inf.HasFocused || inf.About == nil || inf.About.Title != "Shure MV7" {
		t.Fatalf("input tab Facts = HasFocused:%v About:%+v", inf.HasFocused, inf.About)
	}
	foundModel := false
	for _, fact := range inf.About.Facts {
		if fact[0] == "Model" && fact[1] == "base.en" {
			foundModel = true
		}
	}
	if !foundModel {
		t.Fatalf("input About missing STT Model fact: %+v", inf.About.Facts)
	}

	// Dictation Bank tab -> real dictation record.
	p.Do(page.ShowAudioPart{Part: domain.AudioPartBank}, snap)
	bf := p.Facts(snap)
	if !bf.HasFocused || bf.Focused.Kind != domain.DictationKind || bf.Focused.ID != "dict-1" {
		t.Fatalf("bank tab Facts = HasFocused:%v Focused:%+v", bf.HasFocused, bf.Focused)
	}

	// Left section rail -> About card (never blank).
	p.Do(page.Command{Name: "parts"}, snap)
	rf := p.Facts(snap)
	if rf.HasFocused || rf.About == nil || rf.About.Title != "Dictation Bank" {
		t.Fatalf("parts rail Facts = HasFocused:%v About:%+v", rf.HasFocused, rf.About)
	}
}
