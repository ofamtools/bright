package files

import (
	"path/filepath"
	"time"

	"ofam.dev/mabuchii/internal/view"
)

const (
	settingReader = "ui.file_reader"
	// previewBytes is how much of a file the preview reads. Mabuchii reads the rest with record.read_file.
	previewBytes = 128 * 1024
)

// shownFile is the previewed file as it is laid out, kept until the file, the width or the
// way of reading changes.
type shownFile struct {
	path  string
	mod   time.Time
	size  int64
	w     int
	style view.MarkdownStyle
	lines view.Reading
}

func (f shownFile) shows(pv previewData) bool {
	return pv.Path() != "" && !pv.IsDir() && !pv.IsBinary() && pv.matches(f.path, f.size, f.mod, false)
}

func (f shownFile) isLaidOut(w int, style view.MarkdownStyle) bool {
	return f.w == w && f.style == style
}
func (f shownFile) text() view.Reading { return f.lines }

// readPreview lays out the previewed file in w columns.
func (s *pickerState) readPreview(w int, style view.MarkdownStyle) view.Reading {
	pv := s.preview
	if !s.reading.shows(pv) || !s.reading.isLaidOut(w, style) {
		s.reading = shownFile{
			path: pv.Path(), mod: pv.ModTime(), size: pv.Size(), w: w, style: style,
			lines: view.Read(filepath.Base(pv.Path()), pv.Text(), w, style),
		}
	}
	return s.reading.text()
}
