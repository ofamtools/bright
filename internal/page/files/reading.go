package files

import (
	"path/filepath"
	"time"

	"bright/internal/view"
)

const (
	settingReader = "ui.file_reader"
	// previewBytes is how much of a file the preview reads. Bright reads the rest with record.read_file.
	previewBytes = 128 * 1024
)

// shownFile is the previewed file as it is laid out, kept until the file, the width or the
// way of reading changes.
type shownFile struct {
	path  string
	mod   time.Time
	size  int64
	w     int
	plain bool
	lines view.Reading
}

func (f shownFile) shows(pv previewData) bool {
	return pv.Path() != "" && !pv.IsDir() && !pv.IsBinary() && pv.matches(f.path, f.size, f.mod, false)
}

func (f shownFile) isLaidOut(w int, plain bool) bool { return f.w == w && f.plain == plain }
func (f shownFile) text() view.Reading               { return f.lines }

// readPreview lays out the previewed file in w columns.
func (s *pickerState) readPreview(w int, plain bool) view.Reading {
	pv := s.preview
	if !s.reading.shows(pv) || !s.reading.isLaidOut(w, plain) {
		s.reading = shownFile{
			path: pv.Path(), mod: pv.ModTime(), size: pv.Size(), w: w, plain: plain,
			lines: view.Read(filepath.Base(pv.Path()), pv.Text(), w, plain),
		}
	}
	return s.reading.text()
}
