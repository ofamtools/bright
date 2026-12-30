package buildinfo

import (
	_ "embed"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"sync"
)

//go:embed changelog.json
var changelogJSON []byte

// ChangelogEntry is one release in the embedded changelog, ordered latest-first. Changes are
// the lines as text; Details are the same lines with what the What's new page needs.
type ChangelogEntry struct {
	Version string   `json:"version"`
	Date    string   `json:"date"`
	Summary string   `json:"summary"`
	Changes []string `json:"changes"`
	Details []Change `json:"details,omitempty"`

	RepairOf string `json:"repairOf,omitempty"` // the release that this one repairs
}

// Step is one key to press and what happens then. A step without a key is done by hand.
// "a or b" means either key, "g 4" two keys in a row.
type Step struct {
	Key  string `json:"key,omitempty"`
	Does string `json:"does"`
}

// Change is one line of a release. In the file it is a plain text, or an object with the text
// and how to try the change.
type Change struct {
	Text    string `json:"text"`
	Where   string `json:"where,omitempty"`   // how to get there, in words
	Open    string `json:"open,omitempty"`    // what "take me there" opens: a page or an action
	Steps   []Step `json:"steps,omitempty"`   // keys in order
	Look    string `json:"look,omitempty"`    // what to look for, or to look at when there are no keys
	Expect  string `json:"expect,omitempty"`  // the result
	Setting string `json:"setting,omitempty"` // the setting that turns it off
	Feature string `json:"feature,omitempty"` // feature tag
}

// UnmarshalJSON reads a plain line or an object.
func (c *Change) UnmarshalJSON(raw []byte) error {
	if len(raw) > 0 && raw[0] == '"' {
		*c = Change{}
		return json.Unmarshal(raw, &c.Text)
	}
	type plain Change
	return json.Unmarshal(raw, (*plain)(c))
}

// UnmarshalJSON keeps Changes as the text of every line.
func (e *ChangelogEntry) UnmarshalJSON(raw []byte) error {
	var in struct {
		Version string   `json:"version"`
		Date    string   `json:"date"`
		Summary string   `json:"summary"`
		Changes []Change `json:"changes"`

		RepairOf string `json:"repairOf"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return err
	}
	*e = ChangelogEntry{Version: in.Version, Date: in.Date, Summary: in.Summary, Details: in.Changes, RepairOf: in.RepairOf}
	for _, c := range in.Changes {
		e.Changes = append(e.Changes, c.Text)
	}
	return nil
}

var (
	keyTerm  = regexp.MustCompile(`\[\[([^\]]+)\]\]`)
	codeSpan = regexp.MustCompile("`([^`]+)`")
)

// KeyTerms are the [[Key Terms]] of a changelog text, and CodeSpans what it has in backticks.
func KeyTerms(text string) []string  { return firstGroups(keyTerm, text) }
func CodeSpans(text string) []string { return firstGroups(codeSpan, text) }

func firstGroups(re *regexp.Regexp, text string) []string {
	var out []string
	for _, m := range re.FindAllStringSubmatch(text, -1) {
		out = append(out, m[1])
	}
	return out
}

// PlainText is a changelog text without the marks around key terms and code.
func PlainText(text string) string {
	return strings.NewReplacer("[[", "", "]]", "", "`", "").Replace(text)
}

// FeatureOf is the feature tag of line i: its own, else its first key term, else the first of
// the summary.
func (e ChangelogEntry) FeatureOf(i int) string {
	if i < 0 || i >= len(e.Details) {
		return ""
	}
	if f := e.Details[i].Feature; f != "" {
		return f
	}
	for _, text := range []string{e.Details[i].Text, e.Summary} {
		if terms := KeyTerms(text); len(terms) > 0 {
			return terms[0]
		}
	}
	return ""
}

// WithoutSteps are the lines that say neither which keys to press nor what to look at.
func (e ChangelogEntry) WithoutSteps() []string {
	var out []string
	for _, c := range e.Details {
		if len(c.Steps) == 0 && strings.TrimSpace(c.Look) == "" {
			out = append(out, c.Text)
		}
	}
	return out
}

var (
	changelogOnce    sync.Once
	changelogEntries []ChangelogEntry
)

// Changelog returns a copy of the embedded release changelog (latest version first).
func Changelog() []ChangelogEntry {
	changelogOnce.Do(func() {
		_ = json.Unmarshal(changelogJSON, &changelogEntries)
	})
	out := make([]ChangelogEntry, len(changelogEntries))
	for i, e := range changelogEntries {
		e.Changes = slices.Clone(e.Changes)
		e.Details = slices.Clone(e.Details)
		out[i] = e
	}
	return out
}
