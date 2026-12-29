package app

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

func TestSupportsKittyGraphics(t *testing.T) {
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
		{"plain xterm", map[string]string{"TERM": "xterm-256color"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := supportsKittyGraphics(func(k string) string { return tc.env[k] })
			if got != tc.want {
				t.Fatalf("supportsKittyGraphics(%v) = %v, want %v", tc.env, got, tc.want)
			}
		})
	}
}

func TestEncodeKittyTransmitChunksAndDecodesPNG(t *testing.T) {
	if len(mabuchiiIconPNG) < 100 || !bytes.HasPrefix(mabuchiiIconPNG, []byte{0x89, 'P', 'N', 'G'}) {
		t.Fatalf("embedded mabuchii_icon.png is not a valid PNG (%d bytes)", len(mabuchiiIconPNG))
	}
	seq := encodeKittyTransmit(1, mabuchiiIconPNG)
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
		if len(data) > kittyChunkLimit {
			t.Fatalf("chunk payload %d exceeds %d", len(data), kittyChunkLimit)
		}
		payload.WriteString(data)
	}
	raw, err := base64.StdEncoding.DecodeString(payload.String())
	if err != nil {
		t.Fatalf("base64 decode: %v", err)
	}
	if !bytes.Equal(raw, mabuchiiIconPNG) {
		t.Fatalf("decoded PNG (%d bytes) differs from embedded (%d bytes)", len(raw), len(mabuchiiIconPNG))
	}
}

func TestBrandIconLifecycleUploadPlaceSkipHideAndCleanup(t *testing.T) {
	scr := render.NewScreen(40, 10)
	scr.BeginFrame(vt.ColorDefault)
	scr.SetCursor(5, 3, true)

	var icon brandIcon
	var out bytes.Buffer

	// First frame: uploads PNG + places at (2, 0) + restores hardware cursor.
	icon.begin(true)
	icon.mark(render.Rect{X: 2, Y: 0, W: 2, H: 1})
	icon.sync(&out, scr)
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
	icon.begin(true)
	icon.mark(render.Rect{X: 2, Y: 0, W: 2, H: 1})
	icon.sync(&out, scr)
	if out.Len() != 0 {
		t.Fatalf("unchanged frame should emit nothing, got %q", out.String())
	}

	// Slot overwritten by text: deletes placement.
	out.Reset()
	scr.DrawText(2, 0, 2, "XX", vt.ColorDefault, vt.ColorDefault, 0)
	icon.begin(true)
	icon.mark(render.Rect{X: 2, Y: 0, W: 2, H: 1})
	icon.sync(&out, scr)
	if got := out.String(); got != "\x1b_Ga=d,d=i,i=1,p=1,q=2\x1b\\" {
		t.Fatalf("covered slot should delete placement, got %q", got)
	}

	// Cleanup deletes uploaded image.
	out.Reset()
	icon.cleanup(&out)
	if got := out.String(); got != "\x1b_Ga=d,d=i,i=1,q=2\x1b\\" {
		t.Fatalf("cleanup should delete image, got %q", got)
	}
}
