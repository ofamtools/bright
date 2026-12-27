package domain

import (
	"cmp"
	"strings"
)

// ReleaseThing is one thing that a release brings, changes or takes away, as its record keeps it: on
// one line of text. Before and After are the values, written for people.
type ReleaseThing struct{ What, Sort, Title, ID, Before, After string }

const releaseThingSep = " · "

// Line is what the record keeps.
func (t ReleaseThing) Line() string {
	parts := []string{t.What + " " + t.Sort, t.Title, t.ID}
	switch {
	case t.Before != "" || t.What == ReleaseChanged:
		parts = append(parts, cmp.Or(t.Before, "nothing")+" → "+cmp.Or(t.After, "nothing"))
	case t.After != "":
		parts = append(parts, t.After)
	}
	return strings.Join(parts, releaseThingSep)
}

// ReadReleaseThing reads a line that Line wrote. Whether the thing exists here is another matter.
func ReadReleaseThing(line string) (ReleaseThing, bool) {
	f := strings.SplitN(line, releaseThingSep, 4)
	if len(f) < 3 {
		return ReleaseThing{}, false
	}
	what, sort, ok := strings.Cut(f[0], " ")
	t := ReleaseThing{What: what, Sort: sort, Title: f[1], ID: f[2]}
	if len(f) == 4 {
		before, after, both := strings.Cut(f[3], " → ")
		if !both {
			before, after = "", f[3]
		}
		t.Before, t.After = before, after
	}
	return t, ok
}

// item is the thing as a comparison of two versions has it.
func (t ReleaseThing) item() ReleaseItem {
	it := ReleaseItem{What: map[string]string{"new": ReleaseNew, "changed": ReleaseChanged}[t.What], Now: Builtin{ID: t.ID, Title: t.Title}}
	if it.What == "" {
		it.What = ReleaseRemoved
	}
	with := func(b Builtin, value string) Builtin {
		if t.Sort != "key" {
			b.Value = value
			return b
		}
		if key, mode, ok := strings.Cut(strings.TrimSuffix(value, ")"), " ("); ok && strings.HasSuffix(value, ")") {
			b.Key, b.Mode = key, mode
		} else if value != "always" {
			b.When = value
		}
		return b
	}
	if it.What == ReleaseChanged {
		was := with(it.Now, t.Before)
		it.Was = &was
	}
	it.Now = with(it.Now, t.After)
	return it
}

// ReadReleaseThings reads the lines on the record of a release into the comparison they were made from,
// as far as a line can say it.
func ReadReleaseThings(version, text string) Release {
	rel := Release{Version: version}
	into := map[string]*[]ReleaseItem{"setting": &rel.Settings, "key": &rel.Keys, "action": &rel.Actions, "page": &rel.Pages, "noun": &rel.Nouns}
	for _, line := range strings.Split(text, "\n") {
		if t, ok := ReadReleaseThing(line); ok && into[t.Sort] != nil {
			*into[t.Sort] = append(*into[t.Sort], t.item())
		}
	}
	return rel
}
