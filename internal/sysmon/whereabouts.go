package sysmon

import (
	"path/filepath"
	"strings"
)

// whereabouts says where paths really lead. /tmp/x and /private/tmp/x are one folder on macOS, so
// two paths can only be compared by the names that it gives. It remembers its answers, and is made
// anew for each look at the computer.
type whereabouts struct {
	machine Machine
	known   map[string]string
}

func newWhereabouts(machine Machine) *whereabouts {
	return &whereabouts{machine: machine, known: map[string]string{}}
}

// names are the path as it is written and where it leads to, in small letters.
func (w *whereabouts) names(path string) []string {
	if !filepath.IsAbs(path) {
		return nil
	}
	written, real := strings.ToLower(filepath.Clean(path)), strings.ToLower(w.real(path))
	if written == real {
		return []string{real}
	}
	return []string{written, real}
}

// real follows the links in the part of the path that exists.
func (w *whereabouts) real(path string) string {
	if real, ok := w.known[path]; ok {
		return real
	}
	real, err := w.machine.Real(path)
	if err != nil {
		if at := strings.LastIndex(path, "/"); at > 0 {
			real = filepath.Join(w.real(path[:at]), path[at+1:])
		} else {
			real = filepath.Clean(path)
		}
	}
	w.known[path] = real
	return real
}
