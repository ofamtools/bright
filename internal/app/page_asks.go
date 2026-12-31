package app

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"unicode"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/confirm"
	"ofam.dev/mabuchii/internal/pipeline"
)

// errMoved means that somebody else wrote the same properties in between.
var errMoved = errors.New("it keeps changing, try again")

// changeForPage saves a change that is made from the record as it is stored now.
func (a *App) changeForPage(e page.Change) {
	if rec, ok := a.store.Latest().Record(e.Ref); ok {
		if patch, err := e.Make(rec); err == nil {
			if change, ok := a.changeOf(e.Ref, patch); ok {
				a.ui.setStatus(e.Said, false)
				a.saveSoon(change, nil, func(error) {})
				return
			}
		}
	}
	a.savedFirst()
	err := errMoved
	for i := 0; i < 20 && errors.Is(err, errMoved); i++ {
		err = a.makeChange(e)
	}
	a.refreshCacheIfNeeded()
	if err != nil {
		a.ui.setStatus("Not saved: "+err.Error(), true)
		return
	}
	a.ui.setStatus(e.Said, false)
}

func (a *App) makeChange(e page.Change) error {
	was, err := a.stored(a.ctxBG(), e.Ref)
	if err != nil {
		return err
	}
	patch, err := e.Make(was)
	if err != nil {
		return err
	}
	_, err = a.store.PatchIf(a.writeOriginCtx(), e.Ref, patch, func(now domain.Record) error {
		for prop := range patch {
			if !reflect.DeepEqual(now.Props[prop], was.Props[prop]) {
				return errMoved
			}
		}
		return nil
	})
	return err
}

// askFirst shows what an action does and runs it after a yes of the owner. The text is made
// again after the yes: what it says must still be what runs.
func (a *App) askFirst(e page.AskFirst) {
	sp, ok := a.actionSpec(e.Action)
	if !ok {
		a.ui.setStatus(fmt.Sprintf("%s: this Mabuchii has no action %s", plainText(e.Label), plainText(e.Action)), true)
		return
	}
	body := a.whatItRuns(sp, e.Args)
	yes := "Run It"
	if e.Fill {
		yes = "Fill It In"
	}
	from := "on this page"
	if f, ok := a.hostedFacts(); ok && f.HasFocused {
		from = "on the page " + f.Focused.Title()
	}
	a.openDialog(overlayConfirm, confirm.Spec(confirm.Options{
		Title: "Run what this page offers?", Badge: "ASKS FIRST", TargetIcon: "▶", TargetColor: "amber",
		TargetLabel: plainText(e.Label), TargetMeta: plainText(from), Body: body, ConfirmLabel: yes, CancelLabel: "Cancel",
		Settle: a.system.settleTime(), HardDanger: sp.Destructive,
	}), func(answer any) {
		if _, yes := answer.(confirm.Accepted); !yes {
			a.ui.setStatus("Nothing was run", false)
			return
		}
		if !a.queue.byUser() { // keys that an agent sent
			a.ui.setStatus("Nothing was run: only you can say yes to this", true)
			return
		}
		sp, ok := a.actionSpec(e.Action) // as it is now
		if !ok {
			a.ui.setStatus("Nothing was run: this Mabuchii has no action "+plainText(e.Action)+" any more", true)
			return
		}
		if a.whatItRuns(sp, e.Args) != body {
			a.askFirst(e)
			a.ui.setStatus("What it runs changed just now: look again", true)
			return
		}
		args := maps.Clone(e.Args)
		if args == nil {
			args = map[string]any{}
		}
		if e.Fill || needsInput(sp, args) {
			if _, builtin := a.catalog.Get(sp.ID); builtin {
				a.askPageAction(page.Ask{Action: sp.ID, Args: args})
			} else {
				a.actionFormFor(sp, args, nil, func(values map[string]any) { a.confirmOrRunAction(sp.ID, values) })
			}
			return
		}
		a.confirmOrRunAction(sp.ID, args)
	})
}

// whatItRuns is an action in words: what it does, each argument in full, and what the records
// that it names would run. It reads the store itself and no cache, because the action does so too.
func (a *App) whatItRuns(sp catalog.ActionSpec, args map[string]any) string {
	var out []string
	a.describeRun(&out, "", sp, args, 0)
	return strings.Join(out, "\n")
}

func (a *App) describeRun(out *[]string, in string, sp catalog.ActionSpec, args map[string]any, depth int) {
	add := func(format string, v ...any) {
		*out = append(*out, in+strings.ReplaceAll(plainText(fmt.Sprintf(format, v...)), "\n", "\n"+in+"  "))
	}
	add("%s", cmp.Or(sp.Title, sp.ID))
	if sp.Description != "" {
		add("%s", sp.Description)
	}
	known := map[string]catalog.ParamSpec{}
	for _, p := range sp.Params {
		known[p.Name] = p
	}
	args = maps.Clone(args)
	if sp.ID == "verb.run" { // what it runs is told instead of the names of it
		if rec, ok := a.recordNamed(known["id"], "verb", args["id"]); ok {
			args["id"] = rec.ID
		}
		target, with, err := dispatch.VerbRunTarget(a.ctxBG(), a.store, args)
		if err != nil {
			add("%s", err)
		} else {
			a.describeAction(out, in+"  ", target, with, depth)
			for _, name := range []string{"id", "actionId", "args"} {
				delete(args, name)
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(args)) {
		p, value := known[name], args[name]
		kind := p.TargetKind
		if p.TargetKindFrom != "" {
			kind = domain.FormatValue(args[p.TargetKindFrom])
		}
		if kind == "" && name == "id" {
			kind = cmp.Or(domain.FormatValue(args["kind"]), sp.Noun)
		}
		rec, found := a.recordNamed(p, kind, value)
		if !found {
			add("%s: %s", domain.HumanName(name), inWords(value))
			continue
		}
		if name == "id" {
			name = kind
		}
		add("%s: %s", domain.HumanName(name), rec.Title())
		a.describeRunOf(out, in+"  ", rec, depth)
	}
	for _, rec := range a.verbsOf(sp.ID) {
		a.describeRunOf(out, in+"  ", rec, depth)
	}
}

// recordNamed is the record that an argument stands for. As when the action runs, a parameter
// that takes a record also takes its title.
func (a *App) recordNamed(p catalog.ParamSpec, kind string, value any) (domain.Record, bool) {
	id := domain.FormatValue(value)
	if kind == "" || id == "" {
		return domain.Record{}, false
	}
	rec, err := a.stored(a.ctxBG(), domain.Ref{Kind: kind, ID: id})
	takesTitle := (p.TargetKind != "" || p.TargetKindFrom != "") && !p.AllowNew && kind != "pane"
	if err != nil && takesTitle && !pipeline.HasVarRef(id) {
		rec, err = a.store.ResolveRef(a.ctxBG(), kind, id)
	}
	return rec, err == nil
}

// describeAction describes an action by its name, also one that is not there.
func (a *App) describeAction(out *[]string, in, id string, args map[string]any, depth int) {
	if sp, ok := a.actionSpec(id); ok {
		a.describeRun(out, in, sp, args, depth)
		return
	}
	text := "Action: " + id
	if len(args) > 0 {
		text += "\nWith: " + inWords(args)
	}
	*out = append(*out, in+strings.ReplaceAll(plainText(text), "\n", "\n"+in+"  "))
}

// describeRunOf adds what a record itself makes run: its command, its steps, or its action.
func (a *App) describeRunOf(out *[]string, in string, rec domain.Record, depth int) {
	if depth > 3 {
		*out = append(*out, in+"… and what that runs in turn")
		return
	}
	add := func(name string, value any) {
		if text := inWords(value); text != "" {
			*out = append(*out, in+plainText(name)+": "+strings.ReplaceAll(plainText(text), "\n", "\n"+in+"  "))
		}
	}
	for _, prop := range []string{"command", "cwd", "harness", "prompt"} {
		add(domain.HumanName(prop), rec.Props[prop])
	}
	if id := rec.StringProp("action"); id != "" {
		args, _ := rec.Props["args"].(map[string]any)
		a.describeAction(out, in, id, args, depth+1)
	}
	var steps []pipeline.StepSpec
	switch rec.Kind {
	case "pipeline":
		steps = pipeline.LoadSteps(a.ctxBG(), a.store, rec)
	case "verb":
		steps = dispatch.VerbRecordSteps(a.ctxBG(), a.store, rec)
	}
	for i, step := range steps {
		name := fmt.Sprintf("Step %d %s", i+1, step.Name)
		for _, text := range []string{step.Prompt, step.Command, step.Expect} {
			add(name, text)
		}
		if step.Action != "" {
			*out = append(*out, in+plainText(name)+":")
			a.describeAction(out, in+"  ", step.Action, step.Args, depth+1)
		}
	}
}

// verbsOf are the active records that define an action, when it is one that somebody composed.
func (a *App) verbsOf(id string) []domain.Record {
	if _, builtin := a.catalog.Get(id); builtin {
		return nil
	}
	recs, _ := a.store.List(a.ctxBG(), domain.Query{Kind: "verb"})
	return slices.DeleteFunc(recs, func(rec domain.Record) bool { return !dispatch.IsVerbActive(rec) || dispatch.VerbActionID(rec) != id })
}

// inWords writes a value without the signs of JSON, one entry on a line.
func inWords(v any) string {
	switch x := v.(type) {
	case map[string]any:
		var out []string
		for _, key := range slices.Sorted(maps.Keys(x)) {
			out = append(out, domain.HumanName(key)+": "+inWords(x[key]))
		}
		return strings.Join(out, "\n")
	case []any:
		out := make([]string, len(x))
		for i, it := range x {
			out[i] = "• " + inWords(it)
		}
		return strings.Join(out, "\n")
	}
	return domain.FormatValue(v)
}

// plainText shows the signs that would hide or turn around a part of a text.
func plainText(text string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r)) {
			return '�'
		}
		return r
	}, text)
}
