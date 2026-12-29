package refpill

import (
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

const maxFileName = 24

// File is one attached file in a text: @/path/to/file or @~/path/to/file. Start and End are its
// place in bytes.
type File struct {
	Start, End  int
	Path, Label string
}

// Files are the attached files in text. Each stands at the start of a line or after a space.
func Files(text string) []File {
	if !strings.Contains(text, "@/") && !strings.Contains(text, "@~/") {
		return nil
	}
	var out []File
	for at := 0; at < len(text); {
		r, size := utf8.DecodeRuneInString(text[at:])
		if unicode.IsSpace(r) {
			at += size
			continue
		}
		end := len(text)
		if n := strings.IndexFunc(text[at:], unicode.IsSpace); n >= 0 {
			end = at + n
		}
		if path, ok := strings.CutPrefix(text[at:end], "@"); ok && namesFile(path) {
			out = append(out, File{Start: at, End: end, Path: path, Label: "📎 " + shortName(filepath.Base(path))})
		}
		at = end
	}
	return out
}

func namesFile(path string) bool {
	if !strings.HasPrefix(path, "/") && !strings.HasPrefix(path, "~/") || strings.HasSuffix(path, "/") {
		return false
	}
	base := filepath.Base(path)
	return base != "." && base != "/" && base != "~"
}

// FileColors are the colours of the pill of a file. They are never those of the focus.
func FileColors(pal render.Palette) (fg, bg vt.Color) {
	bg = pal.Cyan
	if bg == pal.Focus || bg == pal.FocusBg || bg.IsDefault() {
		bg = pal.Emerald
	}
	return pal.Bg, bg
}

// showFiles puts a pill in the place of each file. The text of a code block stays as it is.
func showFiles(text string) string {
	files := Files(text)
	if len(files) == 0 {
		return text
	}
	var out strings.Builder
	at, code := 0, false
	for _, file := range files {
		before := text[at:file.Start]
		for line := range strings.Lines(before) {
			if strings.HasPrefix(strings.TrimSpace(line), "```") {
				code = !code
			}
		}
		out.WriteString(before)
		at = file.Start
		if code {
			continue
		}
		out.WriteString(string(opens) + string(fileMark) + "[" + tidy(file.Label) + "]" + string(closes))
		at = file.End
	}
	out.WriteString(text[at:])
	return out.String()
}

func shortName(base string) string {
	name := withoutStamp(base)
	runes := []rune(name)
	if len(runes) <= maxFileName {
		return name
	}
	ext := filepath.Ext(name)
	if n := len([]rune(ext)); n > 0 && n < maxFileName-4 {
		return string(runes[:maxFileName-n-1]) + "…" + ext
	}
	return string(runes[:maxFileName-1]) + "…"
}

// withoutStamp turns "20261224-165439-a1b2c3d4-diagram.png" into "diagram.png" and
// "clipboard-20261224-165439-a1b2c3d4.png" into "clipboard-a1b2c3d4.png".
func withoutStamp(base string) string {
	if stamped(base) && len(base) > 25 && base[24] == '-' {
		return base[25:]
	}
	if rest, ok := strings.CutPrefix(base, "clipboard-"); ok && stamped(rest) {
		return "clipboard-" + rest[16:]
	}
	return base
}

// stamped reports whether a name begins with YYYYMMDD-HHMMSS- and eight hex digits.
func stamped(s string) bool {
	return len(s) >= 24 && all(s[0:8], isDigit) && s[8] == '-' && all(s[9:15], isDigit) && s[15] == '-' && all(s[16:24], isHex)
}

func isDigit(r rune) bool { return r >= '0' && r <= '9' }
func isHex(r rune) bool   { return isDigit(r) || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F' }

func all(s string, ok func(rune) bool) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return !ok(r) })
}
