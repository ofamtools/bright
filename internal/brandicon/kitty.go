package brandicon

import (
	_ "embed"
	"encoding/base64"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/render"
)

//go:embed mabuchii_icon.png
var iconPNG []byte

//go:embed mabuchii_splash.png
var splashPNG []byte

// chunkLimit is the most payload that the protocol allows in one sequence.
const chunkLimit = 4096

// Wanted reports whether the setting ui.brand_icon asks for the picture in this terminal.
func Wanted(setting string, getenv func(string) string) bool {
	switch strings.ToLower(strings.TrimSpace(setting)) {
	case "emoji", "off", "false":
		return false
	case "image", "kitty", "on", "true":
		return true
	default:
		return supported(getenv)
	}
}

// supported reports whether the terminal shows Kitty graphics, with nothing in between that
// swallows them. TERM and TERM_PROGRAM are set by the terminal itself, so they count before the
// variables that a terminal started from Ghostty or Kitty merely inherits.
func supported(getenv func(string) string) bool {
	env := func(name string) string { return strings.ToLower(strings.TrimSpace(getenv(name))) }
	for _, name := range []string{"TMUX", "STY", "MAB_PANE_ID", "BRIGHT_PANE_ID"} {
		if env(name) != "" {
			return false
		}
	}
	if term := env("TERM"); strings.Contains(term, "ghostty") || strings.Contains(term, "kitty") {
		return true
	}
	switch env("TERM_PROGRAM") {
	case "ghostty", "kitty", "wezterm":
		return true
	case "":
		return env("KITTY_WINDOW_ID") != "" || env("GHOSTTY_RESOURCES_DIR") != ""
	default:
		return false
	}
}

func encodeTransmit(id uint32, png []byte) string {
	encoded := base64.StdEncoding.EncodeToString(png)
	var b strings.Builder
	for off := 0; off < len(encoded); off += chunkLimit {
		end := min(off+chunkLimit, len(encoded))
		more := 0
		if end < len(encoded) {
			more = 1
		}
		if off == 0 {
			fmt.Fprintf(&b, "\x1b_Ga=t,f=100,i=%d,q=2,m=%d;%s\x1b\\", id, more, encoded[off:end])
		} else {
			fmt.Fprintf(&b, "\x1b_Gm=%d;%s\x1b\\", more, encoded[off:end])
		}
	}
	return b.String()
}

func encodePlace(id, placement uint32, r render.Rect) string {
	return fmt.Sprintf("\x1b[%d;%dH\x1b_Ga=p,i=%d,p=%d,c=%d,r=%d,C=1,z=1,q=2\x1b\\", r.Y+1, r.X+1, id, placement, r.W, r.H)
}

func encodeDeletePlacement(id, placement uint32) string {
	return fmt.Sprintf("\x1b_Ga=d,d=i,i=%d,p=%d,q=2\x1b\\", id, placement)
}

// encodeDeleteImage has a capital I, which frees the data of the image too.
func encodeDeleteImage(id uint32) string {
	return fmt.Sprintf("\x1b_Ga=d,d=I,i=%d,q=2\x1b\\", id)
}
