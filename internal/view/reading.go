package view

import (
	"cmp"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// Reading is the text of a file laid out for reading: Markdown as Markdown, JSON as an
// outline, CSV as a table, code with its colours.
type Reading struct {
	format string
	lines  []textLine
}

// Format is how the file is read, in one word for the user.
func (r Reading) Format() string { return r.format }

// Len is the number of lines on the screen.
func (r Reading) Len() int { return len(r.lines) }

// Text is one line without its look.
func (r Reading) Text(i int) string { return r.lines[i].text }

// first are at most limit lines, and one that says how many more there are.
func (r Reading) first(limit int) []textLine {
	over := len(r.lines) - limit
	if limit <= 0 || over <= 0 {
		return r.lines
	}
	return append(r.lines[:limit:limit], textLine{text: fmt.Sprintf("… %d more lines", over), tone: "muted"})
}

// Draw paints one line in w columns.
func (r Reading) Draw(scr *render.Screen, i, x, y, w int, fg, bg vt.Color, pal render.Palette) {
	l := r.lines[i]
	var attrs vt.Attr
	if l.bold {
		attrs = vt.AttrBold
	}
	if l.tone != "" {
		fg = paint(pal, l.tone)
	}
	drawLine(l, scr, x, y, w, fg, bg, attrs, pal)
}

// Read lays out the text of a file in w columns. The name says what it is. AsWritten leaves
// the text as it is in the file.
func Read(name, text string, w int, style MarkdownStyle) Reading {
	return readAs(FormatOf(name), text, max(w, 8), style)
}

// FormatOf is the format of a file by its name, such as "markdown", "json" or "go". It is
// "text" for all that Mabuchii knows no more about.
func FormatOf(name string) string {
	base := strings.ToLower(filepath.Base(name))
	switch base {
	case "makefile", "gnumakefile", "dockerfile", "justfile":
		return "shell"
	case "go.mod", "go.sum", "go.work":
		return "text"
	}
	ext := strings.TrimPrefix(filepath.Ext(base), ".")
	if format, ok := formatNames[ext]; ok {
		return format
	}
	if _, ok := languages[ext]; ok {
		return ext
	}
	return "text"
}

var formatNames = map[string]string{
	"md": "markdown", "markdown": "markdown", "mdx": "markdown",
	"json": "json", "geojson": "json", "ipynb": "json", "webmanifest": "json",
	"jsonl": "jsonl", "ndjson": "jsonl", "csv": "csv", "tsv": "tsv", "tab": "tsv",
	"yml": "yaml", "conf": "ini", "cfg": "ini", "env": "ini", "properties": "ini",
	"js": "javascript", "mjs": "javascript", "cjs": "javascript", "jsx": "javascript", "json5": "javascript", "jsonc": "javascript",
	"ts": "typescript", "tsx": "typescript", "mts": "typescript",
	"py": "python", "pyi": "python", "rb": "ruby", "rake": "ruby", "gemspec": "ruby",
	"sh": "shell", "bash": "shell", "zsh": "shell", "fish": "shell", "mk": "shell",
	"rs": "rust", "kt": "kotlin", "kts": "kotlin", "h": "c", "cc": "cpp", "cxx": "cpp", "hpp": "cpp", "m": "c",
	"htm": "html", "svg": "xml", "xhtml": "html", "vue": "html", "svelte": "html", "plist": "xml",
	"scss": "css", "sass": "css", "less": "css", "exs": "elixir", "ex": "elixir", "patch": "diff",
}

func readAs(format, text string, w int, style MarkdownStyle) Reading {
	text = printable(strings.ReplaceAll(text, "\r\n", "\n"))
	if strings.TrimSpace(text) == "" {
		return Reading{format: format, lines: []textLine{{text: "The file is empty", tone: "muted"}}}
	}
	if style != AsWritten {
		var lines []textLine
		ok := false
		switch format {
		case "markdown":
			lines, ok = markdown(text, w, style), true
		case "json":
			lines, ok = readJSON(text, w)
		case "jsonl":
			lines, ok = readJSONLines(text, w)
		case "csv", "tsv":
			lines, ok = readTable(text, format, w)
		}
		if ok {
			return Reading{format: format, lines: lines}
		}
	}
	lang := languages[format]
	if style == AsWritten {
		lang = language{}
	}
	return Reading{format: format, lines: readCode(text, lang, w)}
}

// printable takes out what a terminal would act on instead of showing it.
func printable(text string) string {
	return strings.Map(func(r rune) rune {
		if r < ' ' && r != '\n' && r != '\t' || r == 0x7f || r >= 0x80 && r < 0xa0 {
			return -1
		}
		return r
	}, text)
}

// A file block is a fenced block in a Markdown text that is laid out as Read does it. The word
// after the format is the most lines that it shows. A fence of the text itself is shorter, so
// it does not end the block.
var fileBlock = regexp.MustCompile("^(`{3,})([a-z0-9]+) read=([0-9]+)( plain)?\n")

// FileBlock puts the text of a file into a Markdown text, so that a view shows it as Read
// does, with at most limit lines.
func FileBlock(name, text string, limit int, plain bool) string {
	longest, run := 0, 0
	for _, r := range text {
		if r != '`' {
			run = 0
			continue
		}
		run++
		longest = max(longest, run)
	}
	fence := strings.Repeat("`", max(3, longest+1))
	flag := ""
	if plain {
		flag = " plain"
	}
	return fence + FormatOf(name) + " read=" + strconv.Itoa(limit) + flag + "\n" + text + "\n" + fence
}

// lastBlock keeps the block that was laid out last: a page asks for the same one several times
// for each frame.
var lastBlock laidOut

type laidOut struct {
	mu    sync.Mutex
	text  string
	w     int
	style MarkdownStyle
	lines []textLine
}

func (l *laidOut) of(text string, w int, style MarkdownStyle) ([]textLine, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lines, l.w == w && l.style == style && l.text == text
}

func (l *laidOut) keep(text string, w int, style MarkdownStyle, lines []textLine) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.text, l.w, l.style, l.lines = text, w, style, lines
}

// readFileBlock lays out a text that begins with a file block. ok is false for all others.
func readFileBlock(text string, w int, style MarkdownStyle) (lines []textLine, ok bool) {
	head := fileBlock.FindStringSubmatch(text)
	if head == nil {
		return nil, false
	}
	if lines, ok := lastBlock.of(text, w, style); ok {
		return lines, true
	}
	body, rest, closed := strings.Cut(text[len(head[0]):], "\n"+head[1])
	if !closed {
		return nil, false
	}
	limit, _ := strconv.Atoi(head[3])
	fileStyle := style
	if head[4] != "" {
		fileStyle = AsWritten
	}
	lines = readAs(head[2], body, max(w, 8), fileStyle).first(limit)
	if rest = strings.TrimSpace(rest); rest != "" {
		lines = append(lines, markdown(rest, w, style)...)
	}
	lastBlock.keep(text, w, style, lines)
	return lines, true
}

func lineOf(spans ...inlineSpan) textLine { return textLine{text: plainText(spans), spans: spans} }

// wrapSpans breaks a line at w columns and keeps the look of each part. It loses no letter.
func wrapSpans(spans []inlineSpan, w int) [][]inlineSpan {
	w = max(w, 1)
	var out [][]inlineSpan
	var cur []inlineSpan
	used := 0
	for _, sp := range spans {
		from := 0
		for i, r := range sp.text {
			rw := render.StringWidth(string(r))
			if used > 0 && used+rw > w {
				if i > from {
					cur = append(cur, inlineSpan{text: sp.text[from:i], look: sp.look})
				}
				out, cur, from, used = append(out, cur), nil, i, 0
			}
			used += rw
		}
		if from < len(sp.text) {
			cur = append(cur, inlineSpan{text: sp.text[from:], look: sp.look})
		}
	}
	return append(out, cur)
}

func pad(s string, w int) string { return s + strings.Repeat(" ", max(0, w-render.StringWidth(s))) }

func padLeft(s string, w int) string { return strings.Repeat(" ", max(0, w-render.StringWidth(s))) + s }

// cutTo shortens a text to w columns and marks the cut.
func cutTo(s string, w int) string {
	if render.StringWidth(s) <= w {
		return s
	}
	used := 0
	for i, r := range s {
		rw := render.StringWidth(string(r))
		if used+rw > w-1 {
			return s[:i] + "…"
		}
		used += rw
	}
	return cmp.Or(s, "…")
}
