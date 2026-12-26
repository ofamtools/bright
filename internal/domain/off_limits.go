package domain

import (
	"cmp"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"unicode"
)

const (
	// OffLimitsSetting is the list of what must not be started on this machine.
	OffLimitsSetting = "agent.off_limits"
	// OffLimitsWord is what one entry of the list is called.
	OffLimitsWord = "block"
	// DefaultHarnessSetting is the program for all that names none.
	DefaultHarnessSetting = "agent.default_harness"
	// OffLimitsOnline blocks all that does not run on this machine itself.
	OffLimitsOnline = "online"
)

// Whether a program or a model runs online: a property of its record.
const (
	OnlineYes     = "yes"
	OnlineNo      = "no"
	OnlineByModel = "by model"
)

// ProgramStart is a program that is about to be started: which agent program somebody asked
// for, and what is really run. Text is a command text that a shell runs afterwards.
type ProgramStart struct {
	Harness string
	Binary  string
	Args    []string
	Model   string // asked for, or said by the record of the program; Args count more
	Text    string
}

// OffLimits is the list of what is off limits here, with what the records say about programs
// and models. The zero value blocks nothing.
type OffLimits struct {
	entries  []string
	programs []programFacts
	models   []modelFacts
}

type programFacts struct {
	id, title, binary, brand, online string
	names                            []string // of its models
	model                            string
}

type modelFacts struct{ program, model, brand, online string }

// NewOffLimits reads the list from its setting and the facts from the harness and profile
// records.
func NewOffLimits(list string, harnesses, profiles []Record) OffLimits {
	l := OffLimits{}
	for _, e := range Strings(list) {
		if e = OffLimitsEntry(e); e != "" && !slices.Contains(l.entries, e) {
			l.entries = append(l.entries, e)
		}
	}
	for _, h := range harnesses {
		l.programs = append(l.programs, programFacts{
			id: h.ID, title: h.Title(), binary: baseName(h.StringProp("binary")), brand: strings.TrimSpace(h.StringProp("brand")),
			online: strings.TrimSpace(h.StringProp("online")), names: Strings(h.Props["modelNames"]), model: h.StringProp("model"),
		})
	}
	for _, p := range profiles {
		l.models = append(l.models, modelFacts{program: p.StringProp("harness"), model: p.StringProp("model"),
			brand: strings.TrimSpace(p.StringProp("brand")), online: strings.TrimSpace(p.StringProp("online"))})
	}
	return l
}

// OffLimitsEntry is an entry of the list in its one form: brand:NAME, program:NAME, model:NAME,
// online, or a bare name that means any of the first three.
func OffLimitsEntry(text string) string {
	text = strings.TrimSpace(text)
	kind, name, ok := strings.Cut(text, ":")
	if kind, name = strings.ToLower(strings.TrimSpace(kind)), strings.TrimSpace(name); ok && slices.Contains([]string{"brand", "program", "model"}, kind) {
		if name == "" {
			return ""
		}
		return kind + ":" + name
	}
	if strings.EqualFold(text, OffLimitsOnline) {
		return OffLimitsOnline
	}
	return text
}

// Entries are the entries of the list, in its order.
func (l OffLimits) Entries() []string { return slices.Clone(l.entries) }

// Empty is true when nothing is off limits.
func (l OffLimits) Empty() bool { return len(l.entries) == 0 }

// Same is true when both would block the same: the list and what the records say.
func (l OffLimits) Same(other OffLimits) bool { return reflect.DeepEqual(l, other) }

// Has is true when an entry is in the list itself.
func (l OffLimits) Has(entry string) bool {
	return slices.ContainsFunc(l.entries, func(e string) bool { return strings.EqualFold(e, entry) })
}

// OffLimitsError says that something was not started, by which entry, and where to change it.
type OffLimitsError struct{ entry, text string }

const offLimitsStart = "Off limits: "

func (e *OffLimitsError) Error() string { return e.text }

// Entry is the entry of the list that blocked it. It is empty when only the text came over
// from another process.
func (e *OffLimitsError) Entry() string { return e.entry }

// IsOffLimits reports whether an error means that the list blocked a start.
func IsOffLimits(err error) bool {
	var blocked *OffLimitsError
	return errors.As(err, &blocked)
}

// SaysOffLimits is IsOffLimits for a text that was stored.
func SaysOffLimits(text string) bool { return strings.HasPrefix(text, offLimitsStart) }

// AsOffLimits gives an error that came as text from the daemon its type back.
func AsOffLimits(err error) error {
	if err != nil && SaysOffLimits(err.Error()) {
		return &OffLimitsError{text: err.Error()}
	}
	return err
}

// OffLimitsWhere says where the list is changed.
func OffLimitsWhere(entry string) string {
	return "Change it on Config › Settings › Off Limits, or with: bright offlimits remove --entry " + shellWord(entry)
}

func shellWord(text string) string {
	if strings.IndexFunc(text, func(c rune) bool {
		return !unicode.IsLetter(c) && !unicode.IsDigit(c) && !strings.ContainsRune(":-_./", c)
	}) < 0 {
		return text
	}
	return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'"
}

// programUse is one agent program of a start, with the models that it names.
type programUse struct {
	facts  programFacts
	known  bool // facts come from a record
	models []string
}

// Check gives an *OffLimitsError when the list blocks a start, and nil when it may go on.
func (l OffLimits) Check(start ProgramStart) error {
	if l.Empty() {
		return nil
	}
	for _, use := range l.uses(start) {
		if entry, why := l.blocks(use); entry != "" {
			text := offLimitsStart + useName(use) + " was not started. The list says “" + entry + "”" + why + "."
			if len(use.models) == 0 && use.facts.online != OnlineNo {
				text += " Which model it would use is not known."
			}
			return &OffLimitsError{entry: entry, text: text + " " + OffLimitsWhere(entry)}
		}
	}
	return nil
}

func useName(use programUse) string {
	name := cmp.Or(use.facts.title, use.facts.id)
	if len(use.models) > 0 && use.facts.online != OnlineNo {
		name += " with the model " + strings.Join(use.models, " and ")
	}
	return name
}

// NotKnown is what the list could mean for a start that it lets through, when nobody can tell
// which model the program will use. It is empty when there is nothing to say.
func (l OffLimits) NotKnown(start ProgramStart) string {
	for _, use := range l.uses(start) {
		var open []string
		for _, e := range l.entries {
			if l.couldMean(e, use) {
				open = append(open, e)
			}
		}
		if len(open) == 0 {
			continue
		}
		if len(use.models) == 0 {
			return "Bright cannot tell which model " + useName(use) + " will use. Off limits here: " + strings.Join(open, ", ")
		}
		for _, m := range use.models {
			for _, e := range open {
				if _, name, _ := strings.Cut(e, ":"); len(modelWords(m)) == 1 && len(modelWords(name)) > 1 && slices.Contains(modelWords(name), modelWords(m)[0]) {
					return "Bright cannot tell whether the model " + m + " of " + useName(use) + " is " + name + ", which is off limits here"
				}
			}
		}
	}
	return ""
}

// couldMean is true when a program could use a model that an entry is about. A program with a
// brand has only the models of that brand.
func (l OffLimits) couldMean(entry string, use programUse) bool {
	kind, name, _ := strings.Cut(entry, ":")
	if use.facts.online == OnlineNo {
		return false
	}
	switch kind {
	case "brand":
		return use.facts.brand == ""
	case "model":
		brand := l.modelBrand(name)
		return use.facts.brand == "" || brand == "" || strings.EqualFold(brand, use.facts.brand)
	}
	return false
}

// uses are the agent programs that a start runs. Other programs are not looked at.
func (l OffLimits) uses(start ProgramStart) []programUse {
	var out []programUse
	add := func(facts programFacts, known bool, args, sets []string, model string) {
		use := programUse{facts: facts, known: known, models: modelsIn(args, sets)}
		if len(use.models) == 0 && namesModel(model) {
			use.models = []string{model}
		}
		out = append(out, use)
	}
	if start.Harness != "" {
		facts, known := l.program(start.Harness)
		if base := baseName(start.Binary); base != "" && facts.binary == "" {
			facts.binary = base
		}
		add(facts, known, start.Args, nil, cmp.Or(start.Model, facts.model))
	}
	found, _ := ProgramsOf(start.Binary, start.Args)
	if start.Binary == "" {
		found = nil
	}
	if start.Text != "" {
		more, _ := ProgramsIn(start.Text)
		found = append(found, more...)
	}
	for _, cmd := range found {
		facts, known := l.program(cmd.Program)
		itself := start.Harness != "" && (facts.online == OnlineNo || slices.ContainsFunc(out, func(u programUse) bool { return u.facts.id == facts.id }))
		if itself || !known && !l.named(baseName(cmd.Program)) {
			continue
		}
		add(facts, known, cmd.Args, cmd.Sets, facts.model)
	}
	return out
}

// named is true for a program that only the list knows.
func (l OffLimits) named(program string) bool {
	return l.Has("program:"+program) || l.Has(program)
}

// program finds a program by its ID or its file. A name that no record has can still be one of
// the names that another program has for its models; then it has the same brand.
func (l OffLimits) program(name string) (facts programFacts, known bool) {
	base := baseName(name)
	for _, p := range l.programs {
		if strings.EqualFold(p.id, base) || p.binary == base {
			return p, true
		}
	}
	for _, p := range l.programs {
		if slices.ContainsFunc(p.names, func(n string) bool { return strings.EqualFold(n, base) }) {
			return programFacts{id: base, binary: base, brand: p.brand, online: p.online}, true
		}
	}
	return programFacts{id: base, binary: base}, false
}

func (l OffLimits) blocks(use programUse) (entry, why string) {
	for _, e := range l.entries {
		kind, name, ok := strings.Cut(e, ":")
		if !ok || !slices.Contains([]string{"brand", "program", "model"}, kind) {
			kind, name = "", e
		}
		if e == OffLimitsOnline {
			switch l.runsOnline(use) {
			case OnlineYes:
				return e, ": only what runs on this machine itself may start"
			case "":
				return e, ", and Bright cannot tell that this runs on this machine itself. If it does, set “online” to “no” in its model profile or program record"
			}
			continue
		}
		if kind != "model" && kind != "brand" && (strings.EqualFold(name, use.facts.id) || strings.EqualFold(name, use.facts.binary)) {
			return e, ""
		}
		if kind != "model" && kind != "program" {
			if strings.EqualFold(name, use.facts.brand) {
				return e, ""
			}
			for _, m := range use.models {
				if strings.EqualFold(name, l.modelBrand(m)) || holdsWords(modelWords(m), modelWords(name)) && kind == "brand" {
					return e, ""
				}
			}
		}
		if kind != "brand" && kind != "program" && slices.ContainsFunc(use.models, func(m string) bool { return sameModel(name, m) }) {
			return e, ""
		}
	}
	return "", ""
}

// runsOnline is yes, no, or empty when nobody knows.
func (l OffLimits) runsOnline(use programUse) string {
	online := use.facts.online
	if online == OnlineYes || online == OnlineNo && len(use.models) == 0 {
		return online
	}
	sure := len(use.models) > 0
	for _, m := range use.models {
		switch l.modelOnline(use.facts.id, m) {
		case OnlineYes:
			return OnlineYes
		case "":
			sure = sure && online == OnlineNo
		}
	}
	if !sure {
		return ""
	}
	return OnlineNo
}

// modelOnline is what the profile of a model says, or else the program that the model is known
// from.
func (l OffLimits) modelOnline(program, model string) string {
	for _, m := range l.models {
		if (m.program == "" || strings.EqualFold(m.program, program)) && (m.online == OnlineYes || m.online == OnlineNo) && slices.Equal(modelWords(m.model), modelWords(model)) {
			return m.online
		}
	}
	if p, ok := l.programOfModel(model); ok && p.online == OnlineYes {
		return OnlineYes
	}
	return ""
}

func (l OffLimits) modelBrand(model string) string {
	for _, m := range l.models {
		if m.brand != "" && namesModel(m.model) && slices.Equal(modelWords(m.model), modelWords(model)) {
			return m.brand
		}
	}
	p, _ := l.programOfModel(model)
	return p.brand
}

func (l OffLimits) programOfModel(model string) (programFacts, bool) {
	for _, p := range l.programs {
		if slices.ContainsFunc(p.names, func(n string) bool { return holdsWords(modelWords(model), modelWords(n)) }) {
			return p, true
		}
	}
	return programFacts{}, false
}

// startOf is the start that the record of a program or a model profile stands for.
func (l OffLimits) startOf(rec Record) ProgramStart {
	if rec.Kind == "profile" {
		return ProgramStart{Harness: rec.StringProp("harness"), Model: rec.StringProp("model"), Args: strings.Fields(rec.StringProp("extraArgs"))}
	}
	return ProgramStart{Harness: rec.ID, Args: strings.Fields(rec.StringProp("interactiveArgs"))}
}

// CheckRecord is Check for a program or a model profile, before anything of it is started.
func (l OffLimits) CheckRecord(rec Record) error { return l.Check(l.startOf(rec)) }

// Mark is why a program or a model profile is off limits, in a few words, or "".
func (l OffLimits) Mark(rec Record) string {
	if entry := l.BlockedBy(rec); entry != "" {
		return "off limits by “" + entry + "”"
	}
	return ""
}

// BlockedBy is the entry of the list that blocks a program or a model profile, or "".
func (l OffLimits) BlockedBy(rec Record) string {
	var blocked *OffLimitsError
	if errors.As(l.CheckRecord(rec), &blocked) {
		return blocked.Entry()
	}
	return ""
}

// EntryFor is the entry that blocks exactly this program or the model of this profile.
func (l OffLimits) EntryFor(rec Record) string {
	if rec.Kind == "profile" {
		if model := rec.StringProp("model"); namesModel(model) {
			return "model:" + model
		}
		return "program:" + rec.StringProp("harness")
	}
	return "program:" + rec.ID
}

// Known are all entries that mean something here: brands, programs, models and online.
func (l OffLimits) Known() []string {
	var brands, programs, models []string
	add := func(to *[]string, entry string) {
		if !slices.ContainsFunc(*to, func(e string) bool { return strings.EqualFold(e, entry) }) {
			*to = append(*to, entry)
		}
	}
	for _, p := range l.programs {
		if p.online == OnlineNo {
			continue
		}
		if p.brand != "" {
			add(&brands, "brand:"+p.brand)
		}
		add(&programs, "program:"+p.id)
		for _, n := range p.names {
			add(&models, "model:"+n)
		}
		if namesModel(p.model) {
			add(&models, "model:"+p.model)
		}
	}
	for _, m := range l.models {
		if m.brand != "" {
			add(&brands, "brand:"+m.brand)
		}
		if namesModel(m.model) && m.online != OnlineNo && !strings.EqualFold(m.model, "local") {
			add(&models, "model:"+m.model)
		}
	}
	slices.Sort(brands)
	slices.Sort(programs)
	slices.Sort(models)
	return slices.Concat([]string{OffLimitsOnline}, brands, programs, models)
}

// Means says what an entry blocks, in words.
func (l OffLimits) Means(entry string) string {
	kind, name, _ := strings.Cut(entry, ":")
	switch {
	case entry == OffLimitsOnline:
		return "everything that runs online"
	case kind == "brand" && name != "":
		return "everything of " + name
	case kind == "program" && name != "":
		return "the program " + name
	case kind == "model" && name != "":
		return "the model " + name
	}
	return "everything called " + entry
}

const (
	offLimitsNote     = "[Off limits on this machine: "
	offLimitsNothing  = "[Nothing is off limits on this machine any more.]"
	offLimitsNoteRest = ". Do not start any of these, also not as your own helpers or from a shell.]"
)

// Note is what an agent is told, in brackets like all that Bright adds to a text. It is empty
// when nothing is off limits.
func (l OffLimits) Note() string {
	if l.Empty() {
		return ""
	}
	words := make([]string, len(l.entries))
	for i, e := range l.entries {
		words[i] = strings.ReplaceAll(l.Means(e), "]", ")")
	}
	return offLimitsNote + strings.Join(words, ", ") + offLimitsNoteRest
}

// NewsSince is the note for an agent that already knows a list. It is empty when the list is
// still the same.
func (l OffLimits) NewsSince(told string) (note, now string) {
	now = strings.Join(l.entries, ",")
	switch {
	case now == told:
		return "", now
	case now == "":
		return offLimitsNothing, now
	}
	return l.Note(), now
}

// WithoutOffLimitsNote is a text as its author wrote it.
func WithoutOffLimitsNote(text string) string {
	trimmed := strings.TrimRight(text, " \n")
	if at := strings.LastIndex(trimmed, offLimitsNote); at >= 0 && strings.HasSuffix(trimmed, offLimitsNoteRest) {
		return strings.TrimRight(trimmed[:at], " \n")
	}
	if rest, ok := strings.CutSuffix(trimmed, offLimitsNothing); ok {
		return strings.TrimRight(rest, " \n")
	}
	return text
}

// FactsMissing names what nobody can say about a program or the model of a profile: its brand,
// or whether it runs online.
func (l OffLimits) FactsMissing(rec Record) []string {
	brand, online := strings.TrimSpace(rec.StringProp("brand")), strings.TrimSpace(rec.StringProp("online"))
	if rec.Kind == "profile" {
		program, _ := l.program(rec.StringProp("harness"))
		model := rec.StringProp("model")
		if program.online != OnlineByModel || !namesModel(model) {
			return nil // as its program says
		}
		brand, online = cmp.Or(brand, l.modelBrand(model)), cmp.Or(online, l.modelOnline(program.id, model))
	}
	var out []string
	if brand == "" && (online == "" || online == OnlineYes) {
		out = append(out, "brand")
	}
	if online == "" {
		out = append(out, "online")
	}
	return out
}

// Knows is true for an entry that blocks something that Bright has a record of.
func (l OffLimits) Knows(entry string) bool {
	one := OffLimits{entries: []string{entry}, programs: l.programs, models: l.models}
	if entry == OffLimitsOnline || slices.ContainsFunc(l.Known(), func(k string) bool { return strings.EqualFold(k, entry) }) {
		return true
	}
	for _, p := range l.programs {
		if one.Check(ProgramStart{Harness: p.id}) != nil || slices.ContainsFunc(p.names, func(n string) bool {
			return one.Check(ProgramStart{Harness: p.id, Model: n}) != nil
		}) {
			return true
		}
	}
	return slices.ContainsFunc(l.models, func(m modelFacts) bool {
		return one.Check(ProgramStart{Harness: m.program, Model: m.model}) != nil
	})
}

// BlocksOnly is true when an entry is about just this program, or just the model of this
// profile, so that switching the record may take it off the list.
func (l OffLimits) BlocksOnly(entry string, rec Record) bool {
	return strings.EqualFold(entry, l.EntryFor(rec)) || rec.Kind == "harness" && strings.EqualFold(entry, "program:"+baseName(rec.StringProp("binary"))) ||
		strings.EqualFold(entry, strings.TrimPrefix(l.EntryFor(rec), "program:")) && rec.Kind == "harness"
}

func baseName(path string) string {
	if path = strings.TrimSpace(path); path == "" {
		return ""
	}
	return strings.ToLower(filepath.Base(path))
}

// namesModel is false for words that leave the choice to the program.
func namesModel(model string) bool {
	switch strings.ToLower(strings.TrimSpace(model)) {
	case "", "default", "auto", "none":
		return false
	}
	return true
}

// modelsIn are the models that arguments and variables name.
func modelsIn(args, sets []string) []string {
	var out []string
	add := func(m string) {
		if m = strings.Trim(strings.TrimSpace(m), `"'`); namesModel(m) && !strings.Contains(m, "$") && !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	for _, set := range sets {
		if name, value, _ := strings.Cut(set, "="); strings.HasSuffix(strings.ToUpper(name), "MODEL") {
			add(value)
		}
	}
	for i, arg := range args {
		if arg == "--" {
			break
		}
		flag, value, joined := strings.Cut(arg, "=")
		if !joined && i+1 < len(args) {
			value = args[i+1]
		}
		switch {
		case flag == "-m" || strings.HasPrefix(flag, "--") && strings.HasSuffix(flag, "model") && !strings.ContainsAny(flag, " \n"):
			add(value)
		case !joined && (flag == "-c" || flag == "--config"):
			if model, ok := strings.CutPrefix(strings.ReplaceAll(value, " ", ""), "model="); ok {
				add(model)
			}
		}
	}
	return out
}

// modelWords are the parts of a model's name, without what stands in brackets: gpt-5.1 and
// gpt-5-1 are the same.
func modelWords(model string) []string {
	model, _, _ = strings.Cut(model, "[")
	return strings.FieldsFunc(strings.ToLower(model), func(c rune) bool { return !unicode.IsLetter(c) && !unicode.IsDigit(c) })
}

func holdsWords(all, part []string) bool {
	if len(part) == 0 {
		return false
	}
	for i := 0; i+len(part) <= len(all); i++ {
		if slices.Equal(all[i:i+len(part)], part) {
			return true
		}
	}
	return false
}

// sameModel: a single word holds for every model with that word in its name, so opus holds for
// claude-opus-5-6. A longer name holds only for that model, whoever offers it.
func sameModel(entry, model string) bool {
	want, have := modelWords(entry), modelWords(model)
	if len(want) == 1 {
		return holdsWords(have, want)
	}
	if !strings.Contains(entry, "/") {
		have = modelWords(model[strings.LastIndex(model, "/")+1:])
	}
	return slices.Equal(want, have)
}
