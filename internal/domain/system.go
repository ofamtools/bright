package domain

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Settings of the System page and its actions.
const (
	SystemPageSetting     = "ui.system_page"
	SystemSecondsSetting  = "system.measure_seconds"
	SystemQuietSetting    = "system.quiet_minutes"
	SystemLeftoverSetting = "system.leftover_minutes"
	SystemWaitSetting     = "system.stop_wait_seconds"
	SystemKeepSetting     = "system.keep_paths"
	SystemOwnSetting      = "system.system_paths"
	SystemTempSetting     = "system.leftover_paths"
	SystemWaitsSetting    = "system.waiting_programs"
)

// The three parts of the computer that the System page shows.
const (
	PartCPU    = "cpu"
	PartMemory = "memory"
	PartDisk   = "disk"
)

// How safe it is to stop a program or to free a place on the disk.
const (
	SystemSafe    = "safe"    // it is made again by itself, or nobody uses it
	SystemCareful = "careful" // something is lost or slower, or Bright is not sure
	SystemKeep    = "keep"    // never offered
)

// What can be done with a row. Kill is only offered after Stop did not work.
const (
	SystemStop = "stop"
	SystemKill = "kill"
	SystemFree = "free"
	SystemTrim = "trim"
	// SystemAllow lets the commands of a source run.
	SystemAllow = "allow"
	// SystemRevoke takes that back.
	SystemRevoke = "revoke"
)

// SystemBright is the source of the rows that Bright knows by itself.
const SystemBright = "bright"

// SystemToolRow starts the ID of the row about a source itself.
const SystemToolRow = "source:"

// SystemRow is a program with its children, or a place on the disk.
type SystemRow struct {
	ID       string    `json:"id"`
	Source   string    `json:"source,omitempty"` // a system_source or SystemBright; empty for programs
	Part     string    `json:"part,omitempty"`   // of a row that belongs to one part only
	Name     string    `json:"name"`
	Purpose  string    `json:"purpose,omitempty"`
	Group    string    `json:"group,omitempty"` // pane, bright, leftover, app, system or other
	Belongs  string    `json:"belongs,omitempty"`
	PaneID   string    `json:"paneId,omitempty"`
	TaskID   string    `json:"taskId,omitempty"`
	PID      int       `json:"pid,omitempty"`
	Started  time.Time `json:"started,omitzero"`
	CPU      float64   `json:"cpuPercent"` // of the whole computer, with the children
	Bytes    uint64    `json:"bytes"`      // of memory or of disk, with the children
	OwnBytes uint64    `json:"ownBytes,omitempty"`
	Paths    []string  `json:"paths,omitempty"`
	Used     time.Time `json:"lastUsed,omitzero"`
	Measured time.Time `json:"measuredAt,omitzero"`

	Safety string   `json:"safety"`
	Reason string   `json:"reason"`
	Loses  string   `json:"loses,omitempty"`
	Verbs  []string `json:"verbs,omitempty"`

	Children []SystemRow `json:"children,omitempty"`
}

// Offers reports whether a verb is offered for the row.
func (r SystemRow) Offers(verb string) bool { return slices.Contains(r.Verbs, verb) }

// In reports whether the row belongs in the list of a part. A program is in two of them.
func (r SystemRow) In(part string) bool {
	if r.Part != "" {
		return r.Part == part
	}
	return part == PartCPU || part == PartMemory
}

// Count is the number of programs below the row.
func (r SystemRow) Count() int {
	n := 0
	for _, c := range r.Children {
		n += 1 + c.Count()
	}
	return n
}

// FindSystemRow looks for a row and in the rows below it.
func FindSystemRow(rows []SystemRow, match func(SystemRow) bool) (SystemRow, bool) {
	for _, r := range rows {
		if match(r) {
			return r, true
		}
		if found, ok := FindSystemRow(r.Children, match); ok {
			return found, true
		}
	}
	return SystemRow{}, false
}

// SortSystemRows puts the biggest user of a part first, at every depth. It returns new slices.
func SortSystemRows(rows []SystemRow, part string) []SystemRow {
	out := slices.Clone(rows)
	for i := range out {
		if len(out[i].Children) > 0 {
			out[i].Children = SortSystemRows(out[i].Children, part)
		}
	}
	slices.SortStableFunc(out, func(a, b SystemRow) int {
		if part == PartCPU {
			return cmp.Or(cmp.Compare(b.CPU, a.CPU), cmp.Compare(b.Bytes, a.Bytes), cmp.Compare(a.ID, b.ID))
		}
		return cmp.Or(cmp.Compare(b.Bytes, a.Bytes), cmp.Compare(b.CPU, a.CPU), cmp.Compare(a.ID, b.ID))
	})
	return out
}

// SystemMeter is one part of the computer as a number. Bright is Bright's own share of it.
type SystemMeter struct {
	Part    string  `json:"part"`
	Name    string  `json:"name"`
	Percent float64 `json:"percent"`
	Note    string  `json:"note"`
	Known   bool    `json:"known"`
	Level   string  `json:"level,omitempty"` // warn or error
}

// SystemView is what the System page shows. Nothing in it is stored in the database.
type SystemView struct {
	Meters   []SystemMeter `json:"meters,omitempty"`
	Rows     []SystemRow   `json:"rows"`
	Problems []string      `json:"problems,omitempty"` // a tool that is missing, slow or not understood
	Sizing   bool          `json:"sizing,omitempty"`   // sizes are measured right now
	At       time.Time     `json:"at,omitzero"`
}

// Of lists the rows of a part, the biggest first.
func (v SystemView) Of(part string) []SystemRow {
	var out []SystemRow
	for _, r := range v.Rows {
		if r.In(part) {
			out = append(out, r)
		}
	}
	return SortSystemRows(out, part)
}

// SystemAsk names what to stop, free or trim, by the facts that the person saw.
type SystemAsk struct {
	Verb    string    `json:"verb"`
	Row     string    `json:"row,omitempty"` // for free and trim
	PID     int       `json:"pid,omitempty"` // for stop and kill
	Started time.Time `json:"started,omitzero"`
}

// SystemPlan is one action with everything that its question has to say.
type SystemPlan struct {
	Ask     SystemAsk `json:"ask"`
	Row     SystemRow `json:"row"`
	Paths   []string  `json:"paths,omitempty"` // what goes away
	Real    []string  `json:"-"`               // where those paths lead to
	Bytes   uint64    `json:"bytes"`
	Exe     string    `json:"-"`                 // the file that runs
	Command string    `json:"command,omitempty"` // the tool's own command that does it
	Head    string    `json:"head"`              // which one, in one line
	Text    string    `json:"text"`
	Title   string    `json:"title,omitempty"` // the question, when it is not the usual one of the verb
}

// SystemDone says what came out of an action.
type SystemDone struct {
	Text   string     `json:"text"`
	Freed  uint64     `json:"freed"`
	Again  *SystemAsk `json:"again,omitempty"` // the second question: end it by force
	Failed bool       `json:"failed,omitempty"`
}

// SystemSource is a tool that adds rows to a part of the System page. It is a record, so another
// tool needs no Go code. A command is a list of words; {id} in one is the row's ID.
type SystemSource struct {
	ID, Title, Part string
	Enabled         bool
	Every, Timeout  time.Duration

	List   []string // answers JSON with every row
	One    []string // answers JSON with one row, measured now
	Rows   string   // where the rows are in the answer of List
	Fields map[string]string

	Free       []string
	Plan       []string // says what Trim would remove, and removes nothing
	PlanFields map[string]string
	Trim       []string

	Busy   map[string][]string // by row: while one of these programs runs, the row is in use
	CareIf string              // a note with this word asks for something first
}

// ParseSystemSource reads a system_source record.
func ParseSystemSource(rec Record) SystemSource {
	minutes, seconds := rec.IntProp("everyMinutes"), rec.IntProp("timeoutSeconds")
	src := SystemSource{
		ID: rec.ID, Title: rec.Title(), Part: cmp.Or(rec.StringProp("part"), PartDisk), Enabled: rec.BoolProp("enabled") && !rec.BoolProp("archived"),
		Every: time.Duration(max(1, cmp.Or(minutes, 10))) * time.Minute, Timeout: time.Duration(max(1, cmp.Or(seconds, 120))) * time.Second,
		Rows: rec.StringProp("rowsAt"), CareIf: rec.StringProp("careIf"),
	}
	for name, into := range map[string]*[]string{"list": &src.List, "one": &src.One, "free": &src.Free, "plan": &src.Plan, "trim": &src.Trim} {
		*into = words(rec.Props[name])
	}
	src.Fields, src.PlanFields = stringMap(rec.Props["fields"]), stringMap(rec.Props["planFields"])
	src.Busy = map[string][]string{}
	for id, names := range stringMap(rec.Props["busy"]) {
		src.Busy[id] = splitNames(names)
	}
	return src
}

// Fingerprint changes with everything that decides what runs and how its answer is read.
func (s SystemSource) Fingerprint() string {
	raw, _ := json.Marshal([]any{s.List, s.One, s.Rows, s.Fields, s.Free, s.Plan, s.PlanFields, s.Trim, s.Busy, s.CareIf, s.Part})
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

func splitNames(s string) []string {
	var out []string
	for name := range strings.SplitSeq(s, ",") {
		if name = strings.TrimSpace(name); name != "" {
			out = append(out, name)
		}
	}
	return out
}

// words reads a command: a JSON list, or words with spaces between them. Nothing goes to a shell.
func words(raw any) []string {
	switch t := raw.(type) {
	case []string:
		return slices.Clone(t)
	case []any:
		out := make([]string, 0, len(t))
		for _, w := range t {
			out = append(out, FormatValue(w))
		}
		return out
	case string:
		var list []string
		if json.Unmarshal([]byte(t), &list) == nil {
			return list
		}
		return strings.Fields(t)
	}
	return nil
}

func stringMap(raw any) map[string]string {
	if text, ok := raw.(string); ok {
		var parsed map[string]any
		_ = json.Unmarshal([]byte(text), &parsed)
		raw = parsed
	}
	out := map[string]string{}
	switch t := raw.(type) {
	case map[string]any:
		for k, v := range t {
			out[k] = FormatValue(v)
		}
	case map[string]string:
		for k, v := range t {
			out[k] = v
		}
	}
	return out
}

// SystemSize is a number of bytes in three or four signs: 512M, 36G, 1.5T.
func SystemSize(b uint64) string {
	val, unit := float64(b), "B"
	for _, u := range []string{"K", "M", "G", "T", "P"} {
		if val < 1000 {
			break
		}
		val, unit = val/1024, u
	}
	if val < 9.95 && unit != "B" {
		return fmt.Sprintf("%.1f%s", val, unit)
	}
	return fmt.Sprintf("%.0f%s", val, unit)
}

// SystemPercent is a share, with one digit after the point where that says something.
func SystemPercent(v float64) string {
	if v < 9.95 {
		return fmt.Sprintf("%.1f%%", v)
	}
	return fmt.Sprintf("%.0f%%", v)
}

// SystemSourceKind is the noun of a tool that adds rows.
const SystemSourceKind = "system_source"

// SystemList is the answer on the command line and for agents: the biggest rows of each part.
type SystemList struct {
	SystemView
	Parts map[string][]SystemRow `json:"parts"`
}

// Table shows the rows as text, with one line for each.
func (l SystemList) Table() string {
	var b strings.Builder
	for _, part := range []string{PartCPU, PartMemory, PartDisk} {
		rows, ok := l.Parts[part]
		if !ok {
			continue
		}
		fmt.Fprintf(&b, "%s\n", strings.ToUpper(part))
		for _, r := range rows {
			id := r.ID
			if r.PID > 0 {
				id = fmt.Sprint(r.PID)
			}
			fmt.Fprintf(&b, "  %-28s %6s %6s  %-8s %s (%s): %s\n", id, SystemPercent(r.CPU), SystemSize(r.Bytes), r.Safety, r.Name, r.Belongs, r.Reason)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// Table shows the three numbers as text.
func (v SystemView) Table() string {
	var b strings.Builder
	for _, m := range v.Meters {
		if m.Known {
			fmt.Fprintf(&b, "%-7s %4.0f%%  %s\n", m.Name, m.Percent, m.Note)
		} else {
			fmt.Fprintf(&b, "%-7s not known\n", m.Name)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}
