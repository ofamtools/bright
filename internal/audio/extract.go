package audio

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// ExtractSpeech writes the sound of an audio or video file as a mono 16 kHz WAV into a temporary
// folder. remove deletes that folder and is never nil.
func ExtractSpeech(ctx context.Context, source string) (wav string, remove func(), err error) {
	remove = func() {}
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		return "", remove, errors.New("ffmpeg is needed to read the sound of " + filepath.Base(source) + " (install it with `brew install ffmpeg`)")
	}
	dir, err := os.MkdirTemp("", "bright-speech-*")
	if err != nil {
		return "", remove, err
	}
	remove = func() { _ = os.RemoveAll(dir) }
	wav = filepath.Join(dir, "speech.wav")
	out, err := runCommand(ctx, bin, "-nostdin", "-loglevel", "error", "-i", source, "-vn", "-ac", "1", "-ar", "16000", "-c:a", "pcm_s16le", wav)
	if err != nil {
		remove()
		return "", func() {}, fmt.Errorf("ffmpeg could not read the sound of %s: %s (%w)", filepath.Base(source), strings.TrimSpace(string(out)), err)
	}
	return wav, remove, nil
}
