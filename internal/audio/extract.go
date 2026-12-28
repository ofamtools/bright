package audio

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Video, and audio that not every speech backend reads, by the extension of the file.
var (
	videoFiles  = []string{".mp4", ".mov", ".webm", ".mkv"}
	unevenAudio = []string{".m4a", ".aac", ".opus"}
)

// SpeechFile is the file to transcribe for source: source itself, or its sound as a temporary mono
// 16 kHz WAV. Without ffmpeg audio goes to the backend as it is. remove is never nil.
func SpeechFile(ctx context.Context, source string) (heard string, remove func(), err error) {
	ext, keep := strings.ToLower(filepath.Ext(source)), func() {}
	video := slices.Contains(videoFiles, ext)
	if !video && !slices.Contains(unevenAudio, ext) {
		return source, keep, nil
	}
	wav, remove, err := extractSpeech(ctx, source)
	if err != nil && !video {
		return source, keep, nil
	}
	return wav, remove, err
}

func extractSpeech(ctx context.Context, source string) (string, func(), error) {
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		return "", func() {}, errors.New("ffmpeg is needed to read the sound of " + filepath.Base(source) + " (install it with `brew install ffmpeg`)")
	}
	dir, err := os.MkdirTemp("", "bright-speech-*")
	if err != nil {
		return "", func() {}, err
	}
	remove, wav := func() { _ = os.RemoveAll(dir) }, filepath.Join(dir, "speech.wav")
	if out, err := runCommand(ctx, bin, "-nostdin", "-loglevel", "error", "-i", source, "-vn", "-ac", "1", "-ar", "16000", "-c:a", "pcm_s16le", wav); err != nil {
		remove()
		return "", func() {}, fmt.Errorf("ffmpeg could not read the sound of %s: %s (%w)", filepath.Base(source), strings.TrimSpace(string(out)), err)
	}
	return wav, remove, nil
}
