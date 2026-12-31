package dispatch

import (
	"context"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/optimistic"
)

// ConfirmFirstSetting names the changes that a window shows only when they are saved.
const ConfirmFirstSetting = "ui.confirm_first_changes"

// defaultConfirmFirst are the changes that start or stop work: whoever sees them has to be able to
// rely on them. "lane.status" is a property of a noun, "run.new" the making of such a record.
const defaultConfirmFirst = "lane.status, lane.new, run.status, run.new, run.archived, pipeline.status, " +
	"queue.*, queue_entry.*, release.*, release_part.*, message.*, schedule.enabled, schedule.new, " +
	"service.status, service.new, check_in.*, pane.new, pane.archived, pane.runStatus, worktree.new, worktree.archived"

// newIDArg is the argument with the ID of what an action makes. A window that shows it beforehand
// chose the ID.
const newIDArg = "newId"

// finder looks a record up, where ever the caller has them.
type finder func(domain.Ref) (domain.Record, bool)

// saved finds records as they are saved.
func (d *Dispatcher) saved(ctx context.Context) finder {
	return func(ref domain.Ref) (domain.Record, bool) {
		rec, err := d.store.Get(ctx, ref)
		return rec, err == nil
	}
}

// Shown is what the window has of the records, which is all that a forecast asks.
type Shown interface {
	Record(domain.Ref) (domain.Record, bool)
	Links(domain.Ref) []domain.Relation
	List(domain.Query) []domain.Record
	Setting(id string) (domain.Record, bool)
	ProjectLookup() domain.ProjectLookup
}

// Forecast is what an action is going to change, known before it has run.
type Forecast struct {
	change optimistic.Change
	args   map[string]any
	did    string
}

func (f Forecast) Change() optimistic.Change { return f.change }

// Args are the arguments with which the action does just that, also a moment later.
func (f Forecast) Args() map[string]any { return maps.Clone(f.args) }

// Did tells the owner what was done.
func (f Forecast) Did() string { return f.did }

// forecaster makes a forecast. It is false when it can not tell for certain: then the owner waits
// for the action, as he does for all that have no forecaster.
type forecaster func(now shownNow, args map[string]any) (Forecast, bool)

var forecasters map[string]forecaster

func init() {
	forecasters = map[string]forecaster{
		"record.set": forecastSet, "record.create": forecastCreate, "record.delete": forecastArchive, "record.restore": forecastRestore,
		"task.create": forecastTask, "task.add_subtask": forecastSubtask, "task.mark_today": forecastToday,
		"task.cycle_status": forecastNextStatus, "task.pick_status": forecastStatus, "task.complete": forecastComplete,
		"comment.add": forecastComment, "comment.reply": forecastReply,
		"tag.add": forecastTag(true), "tag.remove": forecastTag(false), "tag.set": forecastTags,
		"relation.add": forecastRelation(true), "relation.remove": forecastRelation(false), "project.assign": forecastProject,
		"task.pick_priority": forecastPick, "bulk.archive": forecastBulkArchive, "lane.archive_finished": forecastLaneArchive,
	}
	for id, spec := range boolPropSpecs {
		if spec.on != "" {
			forecasters[id] = forecastToggle(id)
		}
	}
	for id := range patchPropSpecs {
		if id != "slack.reply" { // it says something to somebody else
			forecasters[id] = forecastPatch(id)
		}
	}
}

// Forecast is false for an action that does more than change records, such as one that starts work,
// and for each that nobody can be certain about beforehand.
func (d *Dispatcher) Forecast(actionID string, args map[string]any, now Shown) (Forecast, bool) {
	spec, ok := d.catalog.Get(actionID)
	if !ok {
		return Forecast{}, false
	}
	of, ok := forecasters[spec.ID]
	if !ok {
		return Forecast{}, false
	}
	given := map[string]any{}
	for _, p := range spec.Params {
		if p.Default != nil {
			given[p.Name] = p.Default
		}
	}
	for name, value := range args {
		if value != nil && (value != "" || spec.KeepsEmpty(name)) {
			given[name] = value
		}
	}
	for _, p := range spec.Params { // a name in words can mean another record by the time that it is saved
		kind := p.TargetKind
		if p.TargetKindFrom != "" {
			kind = strArg(given, p.TargetKindFrom)
		}
		if id := strArg(given, p.Name); kind != "" && kind != "noun" && !p.Multiple && id != "" {
			if _, ok := now.Record(domain.Ref{Kind: kind, ID: id}); !ok {
				return Forecast{}, false
			}
		}
	}
	f, ok := of(shownNow{from: now, at: time.Now(), byAgent: !d.ownersHand(context.Background())}, given)
	if !ok || f.Change().Empty() || !d.ShownFirst(f.Change(), now) {
		return Forecast{}, false
	}
	return f, true
}

// ShownFirst is false for a change that starts or stops work, and for one that a rule of the owner
// hears of: its action can be anything, also one for the window.
func (d *Dispatcher) ShownFirst(change optimistic.Change, now Shown) bool {
	return !confirmsFirst(change, now) && !rulesHear(change, now)
}

func confirmsFirst(change optimistic.Change, now Shown) bool {
	text := defaultConfirmFirst
	if rec, ok := now.Setting(ConfirmFirstSetting); ok {
		text = domain.FormatValue(rec.Props["value"])
	}
	patterns := strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' })
	for _, part := range change.Parts() {
		names := slices.Collect(maps.Keys(part.Patch()))
		if part.New() {
			names = []string{"new"}
		}
		for _, name := range names {
			if saysOnlyOfTheOwner(name) {
				continue
			}
			if slices.ContainsFunc(patterns, func(p string) bool { ok, _ := path.Match(p, part.Ref().Kind+"."+name); return ok }) {
				return true
			}
		}
	}
	return false
}

// saysOnlyOfTheOwner is true for the marks that he puts on a record of any noun.
func saysOnlyOfTheOwner(prop string) bool {
	switch prop {
	case "starred", "pinned", "marked", "unread", "tags":
		return true
	}
	return false
}

func rulesHear(change optimistic.Change, now Shown) bool {
	shown := shownNow{from: now}
	if !shown.on("rules.enabled") {
		return false
	}
	var rules []domain.RuleSpec
	for _, rec := range now.List(domain.Query{Kind: "rule"}) {
		rules = append(rules, domain.ParseRuleSpec(rec))
	}
	if len(rules) == 0 {
		return false
	}
	for _, part := range change.Parts() {
		rec, ok := now.Record(part.Ref())
		if !ok || part.New() {
			continue
		}
		for name, value := range part.Patch() {
			tr := domain.PropertyTransition{
				Kind: rec.Kind, ID: rec.ID, Title: rec.Title(), Property: name,
				FromValue: rec.StringProp(name), ToValue: domain.FormatValue(value),
			}
			if tr.FromValue == tr.ToValue {
				continue
			}
			for _, tr.Phase = range []string{domain.RulePhaseBefore, domain.RulePhaseAfter} {
				if slices.ContainsFunc(rules, func(r domain.RuleSpec) bool { return domain.RuleMatchesTransition(r, tr) }) {
					return true
				}
			}
		}
	}
	return false
}

// shownNow answers what the forecasters ask of the records.
type shownNow struct {
	from    Shown
	at      time.Time
	byAgent bool
}

func (n shownNow) Record(ref domain.Ref) (domain.Record, bool) { return n.from.Record(ref) }
func (n shownNow) Links(ref domain.Ref) []domain.Relation      { return n.from.Links(ref) }
func (n shownNow) List(kind string) []domain.Record            { return n.from.List(domain.Query{Kind: kind}) }

// today is the date of the owner, and stamp the moment as records have it.
func (n shownNow) today() string { return n.at.Local().Format("2006-01-02") }
func (n shownNow) stamp() string { return n.at.UTC().Format(time.RFC3339) }

// on is a setting that is on unless the owner turned it off.
func (n shownNow) on(setting string) bool {
	rec, ok := n.from.Setting(setting)
	if !ok {
		return true
	}
	value, has := rec.Prop("value")
	return !has || value == nil || value == "" || domain.Truthy(value)
}

func (n shownNow) schema(kind string) domain.NounSchema {
	noun, _ := n.Record(domain.Ref{Kind: "noun", ID: kind})
	return domain.ResolveFields(noun.NounSchema(), n.Record)
}

func (n shownNow) named(args map[string]any) (domain.Record, bool) {
	return n.Record(domain.Ref{Kind: strArg(args, "kind"), ID: strArg(args, "id")})
}

func (n shownNow) task(args map[string]any) (domain.Record, bool) {
	return n.Record(domain.Ref{Kind: "task", ID: strArg(args, "id")})
}

// projects are the projects that the store gives something new: those that were named, or else those
// of what it belongs to, or else the active one. It is false when a name is none that it knows.
func (n shownNow) projects(explicit []string, parents ...domain.Ref) (ids []string, ok bool) {
	add := func(id string) bool {
		_, ok := n.Record(domain.Ref{Kind: "project", ID: id})
		if ok && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
		return ok
	}
	for _, id := range explicit {
		if id = strings.TrimSpace(id); id != "" && !add(id) {
			return nil, false
		}
	}
	if len(ids) > 0 {
		return ids, true
	}
	for _, ref := range parents {
		rec, found := n.Record(ref)
		if !found {
			continue
		}
		for _, project := range domain.ResolveProjects(rec, n.from.ProjectLookup()) {
			add(project.ID)
		}
	}
	if len(ids) == 0 {
		if id := domain.Env("PROJECT_ID"); id != "" {
			add(id)
		}
	}
	if active, has := n.from.Setting("project.active"); has && len(ids) == 0 {
		add(strings.TrimSpace(active.StringProp("value")))
	}
	return ids, true
}
