package audio

import "testing"

func TestOnlyVideoNeedsFFmpeg(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, name := range []string{"a.wav", "a.M4A"} {
		if heard, remove, err := SpeechFile(t.Context(), name); heard != name || remove == nil || err != nil {
			t.Errorf("%s: %q, %v", name, heard, err)
		}
	}
	if _, remove, err := SpeechFile(t.Context(), "a.mp4"); err == nil || remove == nil {
		t.Errorf("video without ffmpeg: %v", err)
	}
}
