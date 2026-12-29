package gittrack

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// policy is the user's choice of what to track.
type policy struct {
	track          bool
	createProjects bool
	ignore         []string
	allow          []string
}

func readPolicy(ctx context.Context, st *store.Store) policy {
	value := func(id string) any {
		rec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: id})
		if err != nil {
			return nil // a database without settings does not track
		}
		v, _ := rec.Prop("value")
		return v
	}
	p := policy{
		track:          domain.Truthy(value(store.GitTrackSetting)),
		createProjects: domain.Truthy(value(store.GitProjectSetting)),
	}
	for _, raw := range domain.Strings(value(store.GitIgnoreSetting)) {
		path, allow := strings.CutPrefix(strings.TrimSpace(raw), "!")
		if path = domain.ResolveCwd(path); !filepath.IsAbs(path) {
			continue
		}
		if allow {
			p.allow = append(p.allow, canonical(path))
		} else {
			p.ignore = append(p.ignore, canonical(path))
		}
	}
	return p
}

func (p policy) tracks() bool { return p.track }

func (p policy) makesProjects() bool { return p.createProjects }

// Folders that never hold a repo someone works on: temp folders, and any folder of these names.
var (
	tempRoots   = []string{"/tmp", "/private/tmp", "/var/folders", "/private/var/folders", "/var/tmp", "/private/var/tmp"}
	ignoreParts = append([]string{"/.claude/jobs/", "/.git/"}, madeAgain...)
	// madeAgain is what a program puts there again by itself, so no copy of it is needed.
	madeAgain = []string{
		"/node_modules/", "/.cache/", "/Library/Caches/", "/go/pkg/mod/", "/.cargo/", "/.rustup/",
		"/.npm/", "/.gem/", "/.venv/", "/site-packages/", "/.terraform/",
	}
)

// ignores reports whether a canonical path is left alone.
func (p policy) ignores(path string) bool {
	inside := func(dirs []string) bool {
		for _, d := range dirs {
			if within(path, d) {
				return true
			}
			if ok, _ := filepath.Match(d, path); ok {
				return true
			}
		}
		return false
	}
	switch {
	case inside(p.allow):
		return false
	case inside(p.ignore), inside(tempRoots), within(path, canonical(os.TempDir())):
		return true
	}
	for _, part := range ignoreParts {
		if strings.Contains(path+"/", part) {
			return true
		}
	}
	return false
}
