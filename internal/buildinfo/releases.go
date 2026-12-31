package buildinfo

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"ofam.dev/mabuchii/internal/domain"
)

// releases.json says what each release added, changed and removed, newest first. builtins.json
// is everything that came with the newest of them: the next release is compared with it. The
// command `bright release compare` writes both, and only releases.json is part of the build.
const (
	releasesFile = "releases.json"
	builtinsFile = "builtins.json"
)

//go:embed releases.json
var releasesJSON []byte

var releases = sync.OnceValue(func() []domain.Release {
	var out []domain.Release
	_ = json.Unmarshal(releasesJSON, &out) // TestComparedReleasesAreInTheChangelog reads it
	return out
})

// Release is what a release added, changed and removed, if it was compared with the one before.
func Release(version string) (domain.Release, bool) {
	i := slices.IndexFunc(releases(), func(r domain.Release) bool { return r.Version == version })
	if i < 0 {
		return domain.Release{}, false
	}
	return releases()[i], true
}

// PageRemovedIn reports the release that removed page id (and its title), if a release in
// releases.json removed it and no newer release added it back.
func PageRemovedIn(id string) (version, title string, ok bool) {
	return pageRemovedIn(releases(), id)
}

func pageRemovedIn(all []domain.Release, id string) (version, title string, ok bool) {
	if id == "" {
		return "", "", false
	}
	for _, r := range all {
		for _, p := range r.Pages {
			if p.Now.ID != id {
				continue
			}
			if p.What == domain.ReleaseRemoved {
				return r.Version, p.Now.Title, true
			}
			return "", "", false
		}
	}
	return "", "", false
}

// StoreRelease compares now with the release before it and writes the result into dir. The
// second result is false when that release is stored already. Without a release before, it
// only keeps now for the next one.
func StoreRelease(dir string, now domain.Builtins) (domain.Release, bool, error) {
	at, ok := parseSemver(now.Version)
	if !ok {
		return domain.Release{}, false, fmt.Errorf("%q is no version such as v0.3.86", now.Version)
	}
	var before domain.Builtins
	var stored []domain.Release
	if err := errors.Join(readJSON(filepath.Join(dir, builtinsFile), &before), readJSON(filepath.Join(dir, releasesFile), &stored)); err != nil {
		return domain.Release{}, false, err
	}
	diff := domain.CompareBuiltins(before, now)
	if was, known := parseSemver(before.Version); known {
		switch order := compareSemver(was, at); {
		case order == 0 && diff.Size() == 0:
			if i := slices.IndexFunc(stored, func(r domain.Release) bool { return r.Version == now.Version }); i >= 0 {
				return stored[i], false, nil
			}
			return diff, false, nil
		case order == 0:
			return domain.Release{}, false, fmt.Errorf("%s is stored already, and this build differs from it: take %s and %s back from git, then compare again", now.Version, releasesFile, builtinsFile)
		case order > 0:
			return domain.Release{}, false, fmt.Errorf("the stored release %s is newer than %s", before.Version, now.Version)
		}
		if err := os.WriteFile(filepath.Join(dir, releasesFile), releasesText(append([]domain.Release{diff}, stored...)), 0o644); err != nil {
			return domain.Release{}, false, err
		}
	}
	return diff, true, os.WriteFile(filepath.Join(dir, builtinsFile), builtinsText(now), 0o644)
}

func readJSON(path string, into any) error {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err == nil {
		err = json.Unmarshal(raw, into)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// The files have one item on a line, so that their diff shows what a release did.

func releasesText(all []domain.Release) []byte {
	var b bytes.Buffer
	b.WriteString("[")
	for i, r := range all {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, "\n{\"version\":%q,\"since\":%q", r.Version, r.Since)
		writeItems(&b, "keys", r.Keys)
		writeItems(&b, "settings", r.Settings)
		writeItems(&b, "actions", r.Actions)
		writeItems(&b, "pages", r.Pages)
		writeItems(&b, "nouns", r.Nouns)
		b.WriteString("}")
	}
	b.WriteString("\n]\n")
	return b.Bytes()
}

func builtinsText(all domain.Builtins) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "{\"version\":%q", all.Version)
	writeItems(&b, "keys", all.Keys)
	writeItems(&b, "settings", all.Settings)
	writeItems(&b, "actions", all.Actions)
	writeItems(&b, "pages", all.Pages)
	writeItems(&b, "nouns", all.Nouns)
	b.WriteString("}\n")
	return b.Bytes()
}

func writeItems[T any](b *bytes.Buffer, name string, items []T) {
	if len(items) == 0 {
		return
	}
	fmt.Fprintf(b, ",\n%q:[", name)
	enc := json.NewEncoder(b) // ends each item with a line break
	enc.SetEscapeHTML(false)
	b.WriteString("\n")
	for i, item := range items {
		if i > 0 {
			b.WriteString(",")
		}
		_ = enc.Encode(item) // plain data: strings, numbers and bools
	}
	b.WriteString("]")
}
