package files

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"

	"bright/internal/domain"
	"bright/internal/page"
)

// PickAsk asks for one place on the disk. Want is path, file or dir. Start is where the picker
// opens, with the cursor on it.
type PickAsk struct {
	Title string
	Want  domain.PropertyType
	Start string
}

// pick is what the picker was asked for. The zero value asks for nothing: the picker is open to
// look around.
type pick struct {
	about string
	want  domain.PropertyType
}

func (k pick) asks() bool    { return k.want != "" }
func (k pick) title() string { return k.about }

func (k pick) badge() string {
	switch k.want {
	case domain.PropDir:
		return "PICK A FOLDER"
	case domain.PropFile:
		return "PICK A FILE"
	case domain.PropPath:
		return "PICK A FILE OR FOLDER"
	}
	return "FILE PICKER"
}

// takes reports whether a folder, or a file, can be the answer.
func (k pick) takes(isDir bool) bool {
	return k.want == domain.PropPath || k.want == domain.PropDir && isDir || k.want == domain.PropFile && !isDir
}

// takesOnEnter is takes for enter, which goes into a folder when a file can be meant too.
func (k pick) takesOnEnter(isDir bool) bool {
	return k.takes(isDir) && (!isDir || k.want == domain.PropDir)
}

func (k pick) hints() []hint {
	var out []hint
	switch k.want {
	case domain.PropDir:
		out = []hint{{"enter", "pick folder"}, {"P", "pick this one"}, {"l/h", "go in/out"}}
	case domain.PropFile:
		out = []hint{{"enter", "pick file"}, {"l/h", "go in/out"}}
	default:
		out = []hint{{"enter", "pick file"}, {"p", "pick folder"}, {"P", "pick this one"}, {"l/h", "go in/out"}}
	}
	return append(out, hint{"/", "filter"}, hint{"tab", "view"}, hint{".", "hidden"}, hint{"esc", "back"})
}

// PickerSpec is the file picker as a question. It answers with Picked and closes itself.
func PickerSpec(ask PickAsk) page.Spec {
	return page.Spec{
		New: func() page.Page {
			want := cmp.Or(ask.Want, domain.PropPath)
			st := newPickerState()
			st.showOnlyFolders(want == domain.PropDir)
			st.startAt(ask.Start)
			p := &Page{
				st:             st,
				modal:          true,
				protoIdx:       protoCommander,
				defaultProto:   protoCommander,
				defaultSetting: settingModalDefaultView,
				gridCols:       3,
				viewportH:      20,
				pick:           pick{about: ask.Title, want: want},
			}
			p.syncCursor()
			return p
		},
		Keys: pickKeys(cmp.Or(ask.Want, domain.PropPath)),
	}
}

func pickKeys(want domain.PropertyType) []page.Key {
	// One place is asked for, so there is nothing to mark, and nowhere else to go.
	out := slices.DeleteFunc(modalKeys(), func(k page.Key) bool {
		c, _ := k.Intent.(page.Command)
		return slices.Contains([]string{"mark", "clear_marks", "open_page"}, c.Name)
	})
	out = append(out, page.Key{Name: "p", Mode: "normal", Intent: page.Command{Name: "pick_focused"}})
	if want != domain.PropFile {
		out = append(out, page.Key{Name: "P", Mode: "normal", Intent: page.Command{Name: "pick_here"}})
	}
	return out
}

func (p *Page) answerPick(path string) []page.Effect {
	p.searching = false
	return []page.Effect{page.Close{}, page.Result{Value: Picked{Path: path, Paths: []string{path}}}}
}

func (s *pickerState) showOnlyFolders(on bool) {
	s.foldersOnly = on
	s.reloadDir()
}

// startAt opens the folder that a path is in, with the cursor on it. For a path that is gone it
// is the nearest folder above it that is still there.
func (s *pickerState) startAt(path string) {
	path = domain.CleanFSPath(path)
	if !filepath.IsAbs(path) {
		return
	}
	if info, err := os.Stat(path); err == nil && info.IsDir() && !s.foldersOnly {
		s.setDir(path, "")
		return
	}
	dir := filepath.Dir(path)
	for {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			break
		}
		if dir == filepath.Dir(dir) {
			return
		}
		dir = filepath.Dir(dir)
	}
	base, _ := filepath.Rel(dir, path)
	if len(base) > 1 && base[0] == '.' {
		s.showHidden = true // or the cursor could not stand on it
	}
	s.setDir(dir, path)
}
