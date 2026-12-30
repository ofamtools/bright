package brandicon

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

func TestSupported(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want bool
	}{
		{"ghostty term program", map[string]string{"TERM_PROGRAM": "ghostty"}, true},
		{"ghostty resources", map[string]string{"GHOSTTY_RESOURCES_DIR": "/Applications/Ghostty.app/Contents/Resources/ghostty"}, true},
		{"kitty window", map[string]string{"KITTY_WINDOW_ID": "1"}, true},
		{"wezterm", map[string]string{"TERM_PROGRAM": "WezTerm"}, true},
		{"tmux blocks ghostty", map[string]string{"TERM_PROGRAM": "ghostty", "TMUX": "/tmp/tmux-501/default,1,0"}, false},
		{"nested mab pane blocks ghostty", map[string]string{"TERM_PROGRAM": "ghostty", "MAB_PANE_ID": "pane-1"}, false},
		{"nested bright pane blocks ghostty", map[string]string{"TERM_PROGRAM": "ghostty", "BRIGHT_PANE_ID": "pane-1"}, false},
		{"vs code started from ghostty", map[string]string{"TERM": "xterm-256color", "TERM_PROGRAM": "vscode", "GHOSTTY_RESOURCES_DIR": "/g"}, false},
		{"kitty started from iterm", map[string]string{"TERM": "xterm-kitty", "TERM_PROGRAM": "iTerm.app"}, true},
		{"plain xterm", map[string]string{"TERM": "xterm-256color"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := supported(func(k string) string { return tc.env[k] })
			if got != tc.want {
				t.Fatalf("supported(%v) = %v, want %v", tc.env, got, tc.want)
			}
		})
	}
}

func TestEncodeTransmitChunksAndDecodesPNG(t *testing.T) {
	if len(iconPNG) < 100 || !bytes.HasPrefix(iconPNG, []byte{0x89, 'P', 'N', 'G'}) {
		t.Fatalf("embedded mabuchii_icon.png is not a valid PNG (%d bytes)", len(iconPNG))
	}
	seq := encodeTransmit(1, iconPNG)
	if !strings.HasPrefix(seq, "\x1b_Ga=t,f=100,i=1,q=2,m=") {
		t.Fatalf("unexpected transmit prefix: %q", seq[:min(40, len(seq))])
	}
	// Reassemble base64 payload across chunks and verify exact round-trip.
	var payload strings.Builder
	for chunk := range strings.SplitSeq(seq, "\x1b\\") {
		if chunk == "" {
			continue
		}
		_, data, ok := strings.Cut(chunk, ";")
		if !ok {
			t.Fatalf("missing payload separator in chunk %q", chunk)
		}
		if len(data) > chunkLimit {
			t.Fatalf("chunk payload %d exceeds %d", len(data), chunkLimit)
		}
		payload.WriteString(data)
	}
	raw, err := base64.StdEncoding.DecodeString(payload.String())
	if err != nil {
		t.Fatalf("base64 decode: %v", err)
	}
	if !bytes.Equal(raw, iconPNG) {
		t.Fatalf("decoded PNG (%d bytes) differs from embedded (%d bytes)", len(raw), len(iconPNG))
	}
}

func TestIconLifecycleUploadPlaceSkipHideAndCleanup(t *testing.T) {
	scr := render.NewScreen(40, 10)
	scr.BeginFrame(vt.ColorDefault)
	scr.SetCursor(5, 3, true)

	var icon Icon
	var out bytes.Buffer

	// First frame: uploads PNG + places at (2, 0) + restores hardware cursor.
	if got := icon.Label("🏮 mabuchii"); got != "🏮 mabuchii" {
		t.Fatalf("without the picture the emoji stays, got %q", got)
	}
	icon.Begin(true)
	if got := icon.Label("🏮 mabuchii"); got != "   mabuchii" {
		t.Fatalf("the picture needs two blank cells, got %q", got)
	}
	icon.Mark(2, 0)
	icon.Sync(&out, scr, 0)
	first := out.String()
	if !strings.Contains(first, "a=t,f=100,i=1,q=2") {
		t.Fatalf("first sync missing transmit: %q", first)
	}
	if !strings.Contains(first, "\x1b[1;3H\x1b_Ga=p,i=1,p=1,c=2,r=1,C=1,z=1,q=2\x1b\\") {
		t.Fatalf("first sync missing placement at row 1 col 3: %q", first)
	}
	if !strings.Contains(first, "\x1b[4;6H\x1b[?25h") {
		t.Fatalf("first sync did not restore cursor: %q", first)
	}

	// Second unchanged frame: emits nothing.
	out.Reset()
	icon.Begin(true)
	icon.Mark(2, 0)
	icon.Sync(&out, scr, 0)
	if out.Len() != 0 {
		t.Fatalf("unchanged frame should emit nothing, got %q", out.String())
	}

	// WezTerm loses the picture when its cells are written again: another colour below it, or
	// a flush of the whole screen, places it again without another upload.
	const place = "a=p,i=1,p=1"
	out.Reset()
	scr.FillRect(render.Rect{X: 2, Y: 0, W: 2, H: 1}, ' ', vt.ColorDefault, vt.RGB(200, 80, 20), 0)
	icon.Sync(&out, scr, 2)
	if got := out.String(); !strings.Contains(got, place) || strings.Contains(got, "a=t") {
		t.Fatalf("recoloured slot should place again without upload, got %q", got)
	}
	out.Reset()
	icon.Sync(&out, scr, 2)
	if out.Len() != 0 {
		t.Fatalf("same colour again should emit nothing, got %q", out.String())
	}
	icon.Sync(&out, scr, 40*10)
	if !strings.Contains(out.String(), place) {
		t.Fatalf("full redraw should place again, got %q", out.String())
	}

	// Slot overwritten by text: deletes placement.
	out.Reset()
	scr.DrawText(2, 0, 2, "XX", vt.ColorDefault, vt.ColorDefault, 0)
	icon.Begin(true)
	icon.Mark(2, 0)
	icon.Sync(&out, scr, 0)
	if got := out.String(); got != "\x1b_Ga=d,d=i,i=1,p=1,q=2\x1b\\" {
		t.Fatalf("covered slot should delete placement, got %q", got)
	}

	// Cleanup deletes uploaded image.
	out.Reset()
	icon.Cleanup(&out)
	if got := out.String(); got != "\x1b_Ga=d,d=I,i=1,q=2\x1b\\" {
		t.Fatalf("cleanup should delete image, got %q", got)
	}
}

func TestSplashIconLifecycleUploadPlaceAndClear(t *testing.T) {
	if len(splashPNG) < 1000 || !bytes.HasPrefix(splashPNG, []byte{0x89, 'P', 'N', 'G'}) {
		t.Fatalf("embedded mabuchii_splash.png is not a valid PNG (%d bytes)", len(splashPNG))
	}
	scr := render.NewScreen(80, 28)
	scr.BeginFrame(vt.ColorDefault)

	var icon Icon
	var out bytes.Buffer
	slot := render.Rect{X: 29, Y: 6, W: 22, H: 11}

	icon.BeginSplash(true)
	icon.MarkSplash(slot)
	icon.SyncSplash(&out, scr, 80*28)
	first := out.String()
	if !strings.Contains(first, "a=t,f=100,i=2,q=2") {
		t.Fatalf("splash sync missing transmit for image id 2")
	}
	if !strings.Contains(first, "\x1b[7;30H\x1b_Ga=p,i=2,p=2,c=22,r=11,C=1,z=1,q=2\x1b\\") {
		t.Fatalf("splash sync missing placement at row 7 col 30: %q", first[:min(240, len(first))])
	}

	// Next partial-flush animation frame skips redundant re-placement.
	out.Reset()
	icon.BeginSplash(true)
	icon.MarkSplash(slot)
	icon.SyncSplash(&out, scr, 40)
	if out.Len() != 0 {
		t.Fatalf("unchanged splash slot on partial flush should emit nothing, got %d bytes", out.Len())
	}

	// Leaving splash frees image id 2 completely.
	out.Reset()
	icon.ClearSplash(&out)
	if got := out.String(); got != "\x1b_Ga=d,d=I,i=2,q=2\x1b\\" {
		t.Fatalf("ClearSplash should delete image id 2, got %q", got)
	}
}
