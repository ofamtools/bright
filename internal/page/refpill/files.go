package refpill

import (
	"strings"

	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/pill"
)

// File is one attached file in a text: @/path/to/file or @~/path/to/file. Start and End are its
// place in bytes.
type File = pill.FileToken

// Files are the attached files in text. Each stands at the start of a line or after a space.
func Files(text string) []File { return pill.FindFileTokens(text) }

// FileColors are the colours of the pill of a file. They are never those of the focus.
func FileColors(pal render.Palette) (fg, bg vt.Color) { return pill.AccentColors(pal) }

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
		out.WriteString(pill.EncodeInline(0, true, "["+tidy(file.Label)+"]"))
		at = file.End
	}
	out.WriteString(text[at:])
	return out.String()
}
