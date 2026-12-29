// Package settings is the model under the form of the Hyperskills set: the
// settings of one pipeline, how a key changes each, and what makes one wrong.
package settings

import (
	"slices"
	"strconv"
	"strings"
)

// The kinds of a setting.
const (
	Text = iota
	Number
	Choice
	Toggle
	Action
)

// Sections returns the names of the groups the settings are in.
func Sections() []string { return []string{"General", "Retry", "Notify", "Danger"} }

// Field is one setting. Its value is always text; the kind says how keys change it.
type Field struct {
	id, label, help string
	section, kind   int
	opts            []string
	lo, hi          int
	val, saved      string
	good            string // the last value that passed its check: what the pipeline runs with
	// check returns what is wrong with v, or "". get reads the other fields.
	check func(v string, get func(id string) string) string
}

// Pipeline returns the settings of the sample pipeline, fresh on every call.
func Pipeline() []*Field {
	fs := []*Field{
		{id: "name", label: "Name", section: 0, kind: Text, val: "release-0.4",
			help: "How the pipeline is called in lists and logs.",
			check: func(v string, _ func(string) string) string {
				switch {
				case strings.TrimSpace(v) == "":
					return "the name is empty"
				case strings.Contains(v, " "):
					return "the name has a space"
				}
				return ""
			}},
		{id: "trigger", label: "Trigger", section: 0, kind: Choice, val: "on a tag",
			opts: []string{"on a tag", "on a push", "on a schedule", "by hand"},
			help: "What starts a run."},
		{id: "enabled", label: "Enabled", section: 0, kind: Toggle, val: "on",
			help: "When off, the trigger is seen and nothing starts."},
		{id: "retries", label: "Retries", section: 1, kind: Number, val: "2", lo: 0, hi: 10,
			help: "How often a failed stage runs again. 0 to 10."},
		{id: "backoff", label: "Backoff", section: 1, kind: Choice, val: "exponential",
			opts: []string{"none", "linear", "exponential"},
			help: "How the wait grows from one try to the next."},
		{id: "wait", label: "First wait", section: 1, kind: Text, val: "30s",
			help: "The wait before the first retry: a number and s or m.",
			check: func(v string, _ func(string) string) string {
				n := strings.TrimRight(v, "sm")
				if _, err := strconv.Atoi(n); err != nil || len(n) != len(v)-1 {
					return "needs a number and s or m, like 30s"
				}
				return ""
			}},
		{id: "onfail", label: "On failure", section: 2, kind: Toggle, val: "on",
			help: "Send a message when a run fails."},
		{id: "onok", label: "On success", section: 2, kind: Toggle, val: "off",
			help: "Send a message when a run ends well."},
		{id: "channel", label: "Channel", section: 2, kind: Text, val: "#releases",
			help: "Where the messages go. Needed while one of the two above is on.",
			check: func(v string, get func(string) string) string {
				if get("onfail") == "off" && get("onok") == "off" {
					return ""
				}
				if !strings.HasPrefix(v, "#") || len(v) < 2 {
					return "must start with # while messages are on"
				}
				return ""
			}},
		{id: "paused", label: "Paused", section: 3, kind: Toggle, val: "off",
			help: "Stops new runs. Easy to take back, so it asks nothing."},
		{id: "delete", label: "Delete", section: 3, kind: Action, val: "delete pipeline",
			help: "Removes the pipeline for good. It asks for the name first."},
	}
	for _, f := range fs {
		f.open()
	}
	return fs
}

// open remembers the value the form starts with.
func (f *Field) open() { f.saved, f.good = f.val, f.val }

func (f *Field) ID() string    { return f.id }
func (f *Field) Label() string { return f.label }
func (f *Field) Help() string  { return f.help }
func (f *Field) Section() int  { return f.section }
func (f *Field) Kind() int     { return f.kind }
func (f *Field) Value() string { return f.val }
func (f *Field) Saved() string { return f.saved }

// Good is the last value that passed its check: what the pipeline runs with.
func (f *Field) Good() string { return f.good }

// Next is the value that one step to the left or right gives.
func (f *Field) Next(step int) string {
	switch f.kind {
	case Number:
		n, _ := strconv.Atoi(f.val)
		return strconv.Itoa(min(max(n+step, f.lo), f.hi))
	case Choice:
		i := slices.Index(f.opts, f.val)
		return f.opts[(i+step+len(f.opts))%len(f.opts)]
	case Toggle:
		if f.val == "on" {
			return "off"
		}
		return "on"
	}
	return f.val
}

// Changed reports whether the value differs from the one the form opened with.
func (f *Field) Changed() bool { return f.val != f.saved }

// Set gives the field a value without any check.
func (f *Field) Set(v string) { f.val = v }

// Keep marks the value as one the pipeline can run with.
func (f *Field) Keep() { f.good = f.val }

// Problem is what is wrong with the value now, or "". get reads the other fields.
func (f *Field) Problem(get func(string) string) string {
	if f.check == nil {
		return ""
	}
	return f.check(f.val, get)
}
