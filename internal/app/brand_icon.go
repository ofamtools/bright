package app

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"strings"

	"ofam.dev/mabuchii/internal/render"
)

//go:embed assets/mabuchii_icon.png
var mabuchiiIconPNG []byte

const (
	brandIconImageID     uint32 = 1
	brandIconPlacementID uint32 = 1
	brandIconCols               = 2
	brandIconRows               = 1
	kittyChunkLimit             = 4096
)

// brandIcon manages inline Kitty Graphics Protocol rendering of the custom
// Mabuchii glowing lantern icon in the top-left brand badge.
type brandIcon struct {
	active    bool
	uploaded  bool
	placed    bool
	lastRect  render.Rect
	want      bool
	wantRect  render.Rect
	forceSync bool
}

// begin resets per-frame icon state before drawing begins.
func (b *brandIcon) begin(active bool) {
	b.active = active
	b.want = false
	b.wantRect = render.Rect{}
}

// isActive reports whether the custom inline image replaces the emoji glyph this frame.
func (b *brandIcon) isActive() bool { return b.active }

// mark records the 2x1 cell slot reserved for the custom lantern icon this frame.
func (b *brandIcon) mark(r render.Rect) {
	if !b.active || r.W < brandIconCols || r.H < brandIconRows {
		return
	}
	b.want = true
	b.wantRect = render.Rect{X: r.X, Y: r.Y, W: brandIconCols, H: brandIconRows}
}

// invalidate forces the next sync to re-emit the placement (e.g. after terminal resize).
func (b *brandIcon) invalidate() { b.forceSync = true }

// sync uploads and places (or removes) the inline lantern icon after Screen.Flush.
func (b *brandIcon) sync(w io.Writer, s *render.Screen) {
	if w == nil {
		return
	}
	show := b.active && b.want && slotClear(s, b.wantRect)
	if !show {
		if b.placed {
			_, _ = io.WriteString(w, encodeKittyDeletePlacement(brandIconImageID, brandIconPlacementID))
			b.placed = false
			b.lastRect = render.Rect{}
		}
		b.forceSync = false
		return
	}
	if b.uploaded && b.placed && b.lastRect == b.wantRect && !b.forceSync {
		return
	}

	var buf bytes.Buffer
	buf.WriteString("\x1b[?2026h\x1b[?25l")
	if !b.uploaded {
		buf.WriteString(encodeKittyTransmit(brandIconImageID, mabuchiiIconPNG))
		b.uploaded = true
	}
	buf.WriteString(encodeKittyPlace(brandIconImageID, brandIconPlacementID, b.wantRect.X, b.wantRect.Y, b.wantRect.W, b.wantRect.H))
	restoreCursor(&buf, s)
	buf.WriteString("\x1b[?2026l")
	_, _ = w.Write(buf.Bytes())

	b.placed = true
	b.lastRect = b.wantRect
	b.forceSync = false
}

// refresh re-emits the placement after partial badge-only flushes (such as tickBrand).
func (b *brandIcon) refresh(w io.Writer, s *render.Screen) {
	if !b.active || !b.placed {
		return
	}
	b.forceSync = true
	b.sync(w, s)
}

// cleanup removes the uploaded image from the terminal before leaving the alt screen.
func (b *brandIcon) cleanup(w io.Writer) {
	if w == nil || !b.uploaded {
		return
	}
	_, _ = io.WriteString(w, encodeKittyDeleteImage(brandIconImageID))
	b.uploaded = false
	b.placed = false
	b.lastRect = render.Rect{}
}

func slotClear(s *render.Screen, r render.Rect) bool {
	if s == nil {
		return true
	}
	sw, sh := s.Size()
	if r.X < 0 || r.Y < 0 || r.X+r.W > sw || r.Y+r.H > sh {
		return false
	}
	for dy := range r.H {
		for dx := range r.W {
			ch := s.CellAt(r.X+dx, r.Y+dy).Rune
			if ch != 0 && ch != ' ' {
				return false
			}
		}
	}
	return true
}

func restoreCursor(buf *bytes.Buffer, s *render.Screen) {
	if s == nil {
		return
	}
	cx, cy, visible := s.Cursor()
	if !visible {
		return
	}
	sw, sh := s.Size()
	row := max(1, min(cy+1, sh))
	col := max(1, min(cx+1, sw))
	fmt.Fprintf(buf, "\x1b[%d;%dH\x1b[?25h", row, col)
}

// supportsKittyGraphics reports whether the host terminal natively supports
// Kitty Graphics Protocol image placements without a multiplexer swallowing APCs.
func supportsKittyGraphics(getenv func(string) string) bool {
	if getenv == nil {
		return false
	}
	// Do not emit raw APC graphics inside multiplexers or nested Mabuchii/Bright panes.
	if strings.TrimSpace(getenv("TMUX")) != "" ||
		strings.TrimSpace(getenv("STY")) != "" ||
		strings.TrimSpace(getenv("MAB_PANE_ID")) != "" ||
		strings.TrimSpace(getenv("BRIGHT_PANE_ID")) != "" {
		return false
	}
	if strings.TrimSpace(getenv("KITTY_WINDOW_ID")) != "" ||
		strings.TrimSpace(getenv("GHOSTTY_RESOURCES_DIR")) != "" {
		return true
	}
	tp := strings.ToLower(strings.TrimSpace(getenv("TERM_PROGRAM")))
	switch tp {
	case "ghostty", "kitty", "wezterm":
		return true
	}
	termName := strings.ToLower(strings.TrimSpace(getenv("TERM")))
	return strings.Contains(termName, "ghostty") || strings.Contains(termName, "kitty")
}

func (a *App) useInlineBrandIcon(w io.Writer) bool {
	if w != os.Stdout {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(a.ui.settingValue("ui.brand_icon", "auto"))) {
	case "emoji", "off", "false":
		return false
	case "image", "kitty", "on", "true":
		return true
	default:
		return supportsKittyGraphics(os.Getenv)
	}
}

func encodeKittyTransmit(id uint32, pngData []byte) string {
	encoded := base64.StdEncoding.EncodeToString(pngData)
	var b strings.Builder
	for off := 0; off < len(encoded); off += kittyChunkLimit {
		end := min(off+kittyChunkLimit, len(encoded))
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

func encodeKittyPlace(id, placement uint32, x, y, cols, rows int) string {
	return fmt.Sprintf("\x1b[%d;%dH\x1b_Ga=p,i=%d,p=%d,c=%d,r=%d,C=1,z=1,q=2\x1b\\", y+1, x+1, id, placement, cols, rows)
}

func encodeKittyDeletePlacement(id, placement uint32) string {
	return fmt.Sprintf("\x1b_Ga=d,d=i,i=%d,p=%d,q=2\x1b\\", id, placement)
}

func encodeKittyDeleteImage(id uint32) string {
	return fmt.Sprintf("\x1b_Ga=d,d=i,i=%d,q=2\x1b\\", id)
}
