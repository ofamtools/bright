package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	resumeEnv     = "MABUCHII_RESUME" // the file with where the owner was, for the program after an update
	resumePrefix  = "mabuchii-resume-"
	resumeMost    = 16 << 20
	resumeFreshIn = 10 * time.Minute
)

// Resume is where the owner was before an update, as the program before it wrote that down.
type Resume struct {
	at    time.Time
	db    string
	parts map[string]json.RawMessage
	pages map[string]json.RawMessage
}

// resumeFile is what the file holds. Another version reads it: a part that it does not know, or
// cannot read, costs only that part.
type resumeFile struct {
	At    time.Time                  `json:"at"`
	DB    string                     `json:"db"`
	Parts map[string]json.RawMessage `json:"parts"`
	Pages map[string]json.RawMessage `json:"pages"`
}

func (r *Resume) keep(name string, v any) { keepPart(r.parts, name, v) }

func (r *Resume) write() ([]byte, error) {
	return json.Marshal(resumeFile{At: r.at, DB: r.db, Parts: r.parts, Pages: r.pages})
}

func readResume(data []byte) *Resume {
	var f resumeFile
	if json.Unmarshal(data, &f) != nil {
		return nil
	}
	return &Resume{at: f.At, db: f.DB, parts: f.Parts, pages: f.Pages}
}

// fits is whether it was written just now, for the same database.
func (r *Resume) fits(db string, now time.Time) bool {
	age := now.Sub(r.at)
	return r.db == db && age > -time.Minute && age < resumeFreshIn
}

func (r *Resume) part(name string) json.RawMessage      { return r.parts[name] }
func (r *Resume) pageParts() map[string]json.RawMessage { return r.pages }

// TakeResume reads what the program before an update left for this one. Call it before anything
// starts a process: the variable and the file are gone afterwards, whatever is in them.
func TakeResume() *Resume {
	path := os.Getenv(resumeEnv)
	_ = os.Unsetenv(resumeEnv)
	if path == "" || !strings.HasPrefix(filepath.Base(path), resumePrefix) {
		return nil
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	defer os.Remove(path)
	if info.Size() > resumeMost {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return readResume(data)
}

// Environ is env for the new program, with the way to a private file that says where the owner
// is. drop removes the file, for when the program does not start.
func (e *ErrReloadExec) Environ(env []string) (out []string, drop func()) {
	for _, v := range env {
		if !strings.HasPrefix(v, resumeEnv+"=") {
			out = append(out, v)
		}
	}
	sweepResumeFiles(time.Now())
	if len(e.kept) == 0 || len(e.kept) > resumeMost {
		return out, func() {}
	}
	f, err := os.CreateTemp("", resumePrefix+"*") // only the user can read it
	if err != nil {
		return out, func() {}
	}
	drop = func() { _ = os.Remove(f.Name()) }
	_, err = f.Write(e.kept)
	if closed := f.Close(); err != nil || closed != nil {
		drop()
		return out, func() {}
	}
	return append(out, resumeEnv+"="+f.Name()), drop
}

// sweepResumeFiles removes what an older version of Mabuchii, put back by hand, never read.
func sweepResumeFiles(now time.Time) {
	left, _ := filepath.Glob(filepath.Join(os.TempDir(), resumePrefix+"*"))
	for _, path := range left {
		if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() && now.Sub(info.ModTime()) > resumeFreshIn {
			_ = os.Remove(path)
		}
	}
}
