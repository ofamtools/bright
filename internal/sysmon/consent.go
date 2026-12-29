package sysmon

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// Command is one command of a source, as the owner reads it.
type Command struct {
	When string `json:"when"`
	Text string `json:"text"`
	File string `json:"file,omitempty"` // the program that its name leads to; empty when there is none
}

// Consent is the owner's yes to the commands of a source. It keeps them as they were shown.
type Consent struct {
	Title    string    `json:"title"`
	Part     string    `json:"part"`
	Print    string    `json:"print"`
	Commands []Command `json:"commands"`
	Since    time.Time `json:"since"`
}

// NewConsent is what a yes to the source would say now.
func NewConsent(src domain.SystemSource, now time.Time) Consent {
	return Consent{Title: src.Title, Part: src.Part, Print: src.Fingerprint(), Commands: commands(src), Since: now}
}

// Same reports whether both are a yes to the same commands and the same program files.
func (c Consent) Same(o Consent) bool {
	return c.Print == o.Print && slices.Equal(c.Commands, o.Commands)
}

func commands(src domain.SystemSource) []Command {
	var out []Command
	for _, c := range []struct {
		when  string
		words []string
	}{{"To list", src.List}, {"To look at one", src.One}, {"To free one", src.Free}, {"To see what a trim removes", src.Plan}, {"To trim one", src.Trim}} {
		if len(c.words) > 0 {
			out = append(out, Command{When: c.when, Text: commandText(c.words), File: programFile(c.words[0])})
		}
	}
	return out
}

// programFile is the file that runs for a name, behind every link.
func programFile(name string) string {
	path, err := exec.LookPath(name)
	if err != nil {
		return ""
	}
	if path, err = filepath.Abs(path); err != nil {
		return ""
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return path
}

// commandText shows where each word ends, and nothing that a terminal would act on.
func commandText(words []string) string {
	out := make([]string, len(words))
	for i, w := range words {
		out[i] = w
		if quoted := strconv.Quote(w); w == "" || strings.ContainsAny(w, " \t") || quoted != `"`+w+`"` {
			out[i] = quoted
		}
	}
	return strings.Join(out, " ")
}

// Tool is a source whose commands need the owner's yes. Every yes has one, also a yes that is not
// used now, so that the System page shows them all.
type Tool struct {
	ID     string
	Now    Consent // what a yes would say now; nothing in it when the record is gone
	Yes    Consent // what the owner said yes to
	Said   bool    // there is such a yes
	Record bool
	Own    bool // the commands are the ones that Bright brings, which need no yes
	Off    bool // the record is turned off
}

// Allowed reports whether the yes is for what the record says now.
func (t Tool) Allowed() bool { return t.Said && t.Record && t.Yes.Same(t.Now) }

func (t Tool) row() domain.SystemRow {
	shown := t.Now
	if !t.Record {
		shown = t.Yes
	}
	since, allowed := t.Yes.Since.Local().Format("2 Jan 2006 15:04"), "allowed "+t.Yes.Since.Local().Format("2006-01-02")
	r := domain.SystemRow{
		ID: domain.SystemToolRow + t.ID, Source: t.ID, Part: shown.Part, Name: shown.Title, Group: "tool", Safety: domain.SystemCareful, Verbs: []string{domain.SystemRevoke},
	}
	switch {
	case !t.Record:
		r.Belongs, r.Reason = allowed, "You said yes to its commands on "+since+", but its record is gone. The yes would count again for the same record"
	case t.Own:
		r.Belongs, r.Reason = allowed, "Your yes of "+since+" was for other commands. The ones it has now came with Bright and need none"
	case t.Allowed():
		r.Belongs, r.Reason = allowed, "You said yes to its commands on "+since+", so they run. Freeing and trimming still ask"
	case t.Said:
		r.Belongs, r.Reason, r.Verbs = "not allowed any more", "It changed since your yes of "+since+", so nothing of it runs"+t.moved(), []string{domain.SystemAllow, domain.SystemRevoke}
	default:
		r.Belongs, r.Reason, r.Verbs = "not allowed yet", "Its commands never run before you saw them and said yes", []string{domain.SystemAllow}
	}
	if t.Off {
		r.Reason += ". It is turned off now"
	}
	for i, c := range shown.Commands {
		line := domain.SystemRow{
			ID: fmt.Sprintf("%s/%d", r.ID, i), Source: t.ID, Part: r.Part, Name: c.When, Purpose: c.Text, Group: "tool", Belongs: r.Belongs, Safety: r.Safety, Reason: c.Text, Loses: "No program with this name is found now",
		}
		if c.File != "" {
			line.Paths, line.Loses = []string{c.File}, ""
		}
		r.Children = append(r.Children, line)
	}
	r.Purpose = fmt.Sprintf("A tool that adds rows, with %s", count(len(shown.Commands), "command"))
	return r
}

// moved names a program that is another file now.
func (t Tool) moved() string {
	for i, c := range t.Now.Commands {
		if i < len(t.Yes.Commands) && t.Yes.Commands[i].Text == c.Text && t.Yes.Commands[i].File != c.File {
			return ". Its program was " + place(t.Yes.Commands[i].File) + " and is " + place(c.File) + " now"
		}
	}
	return ""
}

func place(file string) string {
	if file == "" {
		return "not found"
	}
	return domain.ShortCwd(file)
}

// Plan is the question that gives a yes, or takes it back.
func (t Tool) Plan(verb string) (domain.SystemPlan, error) {
	about, first, last := t.Now, "Bright will run these commands, as you, without a shell:\n", "Freeing and trimming still ask each time. When something in this record or a program file changes, Bright asks again. Bright does not notice when the content of a script changes."
	switch {
	case verb == domain.SystemRevoke && !t.Said:
		return domain.SystemPlan{}, fmt.Errorf("you did not say yes to %s, so there is nothing to take back", t.Now.Title)
	case verb == domain.SystemRevoke:
		about, first, last = t.Yes, "Bright will not run these commands any more:\n", "Its rows go away. Its record stays, and Bright asks before it runs anything of it again."
	case !t.Record:
		return domain.SystemPlan{}, fmt.Errorf("there is no tool %q", t.ID)
	case t.Own || t.Allowed():
		return domain.SystemPlan{}, fmt.Errorf("the commands of %s are allowed already", t.Now.Title)
	}
	row := t.row()
	row.Name = about.Title
	var b strings.Builder
	b.WriteString(first)
	for _, c := range about.Commands {
		fmt.Fprintf(&b, "%s: %s\n  runs %s\n", c.When, c.Text, place(c.File))
	}
	b.WriteString(last)
	return domain.SystemPlan{
		Ask: domain.SystemAsk{Verb: verb, Row: row.ID}, Row: row, Command: fmt.Sprint(about.Print, about.Commands), Head: "adds rows to " + about.Part, Text: b.String(),
	}, nil
}
