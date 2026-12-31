package dispatch

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/dedup"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/optimistic"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/store/projectnorm"
)

// Each forecaster here says what the handler of the action does to the records that the owner
// looks at. What only follows, such as the relation behind a property, comes when it is saved.

func forecastToggle(actionID string) forecaster {
	return func(now shownNow, args map[string]any) (Forecast, bool) {
		toggle, ok := ToggleOf(actionID, args)
		if !ok {
			return Forecast{}, false
		}
		rec, ok := now.Record(toggle.Ref())
		if !ok {
			return Forecast{}, false
		}
		next := toggle.Next(rec)
		return Forecast{
			change: optimistic.Setting(rec, map[string]any{toggle.Prop(): next}),
			args:   toggle.Args(args, next), did: toggle.Did(next) + " " + short(rec.Title(), 40),
		}, true
	}
}

func forecastPatch(actionID string) forecaster {
	spec := patchPropSpecs[actionID]
	return func(now shownNow, args map[string]any) (Forecast, bool) {
		rec, ok := now.Record(domain.Ref{Kind: spec.kind, ID: strArg(args, "id")})
		if !ok || len(spec.argProp) > 0 {
			return Forecast{}, false
		}
		return Forecast{change: optimistic.Setting(rec, spec.static), args: args, did: short(rec.Title(), 40) + ": " + domain.FormatValue(spec.static["status"])}, true
	}
}

func forecastPick(now shownNow, args map[string]any) (Forecast, bool) {
	rec, ok := now.task(args)
	priority := strArg(args, "priority")
	if !ok || priority == "" { // it opens the picker
		return Forecast{}, false
	}
	return Forecast{change: optimistic.Setting(rec, map[string]any{"priority": priority}), args: args, did: short(rec.Title(), 40) + ": " + priority}, true
}

// forecastSet leaves out what other records hear of: the panes of a lane, and the settings that
// answer with a warning.
func forecastSet(now shownNow, args map[string]any) (Forecast, bool) {
	rec, ok := now.named(args)
	key := strArg(args, "key")
	if !ok || key == "" || key == "id" || key == "kind" {
		return Forecast{}, false
	}
	switch rec.Kind {
	case "lane", "pane":
		if key == "paneId" || key == "orchestratorPaneId" || key == "parentId" || key == "laneId" {
			return Forecast{}, false
		}
	case "setting":
		if rec.ID == domain.DefaultHarnessSetting || rec.ID == domain.OffLimitsSetting {
			return Forecast{}, false
		}
	}
	value := args["value"]
	if value == nil {
		value = ""
	}
	schema := now.schema(rec.Kind)
	value, ok = now.typed(schema, key, value, true)
	if !ok {
		return Forecast{}, false
	}
	if rec.Kind == "task" && key == "status" {
		cascade := strings.EqualFold(domain.FormatValue(value), "done") && now.on("task.cascade_done")
		change, more := now.withStatus(rec, domain.FormatValue(value), cascade)
		return Forecast{change: change, args: args, did: statusDid(rec, domain.FormatValue(value), more)}, true
	}
	label := domain.RecordTimePropLabel(key, []domain.NounSchema{schema})
	return Forecast{change: optimistic.Setting(rec, map[string]any{key: value}), args: args, did: "Changed " + label + " of " + short(rec.Title(), 40)}, true
}

// typed is a value as it is saved. It is false when it names a record in words, and when it is none
// that the property takes: the action says why.
func (n shownNow) typed(schema domain.NounSchema, name string, value any, scalar bool) (any, bool) {
	typed, target, err := typedValue(schema, name, value, scalar)
	if err != nil {
		return nil, false
	}
	if target != "" {
		if _, ok := n.Record(domain.Ref{Kind: target, ID: domain.FormatValue(value)}); !ok {
			return nil, false
		}
	}
	return typed, true
}

// forecastCreate leaves out the nouns of which the same content is kept only once, and those that
// stand for something outside: a folder, a terminal.
func forecastCreate(now shownNow, args map[string]any) (Forecast, bool) {
	kind, id := strArg(args, "kind"), strArg(args, "id")
	props := maps.Clone(jsonMapArg(args, "props"))
	if props == nil {
		props = map[string]any{}
	}
	if title := strArg(args, "title"); title != "" {
		props["title"] = title
	}
	switch kind {
	case "", "dir", "file", "pane", "lane", "run", "change":
		return Forecast{}, false
	}
	if domain.FiledAs(kind, id, props) != kind || dedup.IsReviewableKind(kind) {
		return Forecast{}, false
	}
	if _, isNoun := now.Record(domain.Ref{Kind: "noun", ID: kind}); !isNoun {
		return Forecast{}, false
	}
	ref := domain.Ref{Kind: kind, ID: cmp.Or(id, domain.NewID(kind))}
	if _, there := now.Record(ref); there {
		return Forecast{}, false
	}
	schema := now.schema(kind)
	for name, value := range props {
		typed, ok := now.typed(schema, name, value, false)
		if !ok {
			return Forecast{}, false
		}
		props[name] = typed
	}
	change, ok := now.making(ref, schema, props, createProjects(args, props), parentsOf(kind, props), boolArg(args, withoutProject, false))
	if !ok {
		return Forecast{}, false
	}
	args = maps.Clone(args)
	args["id"] = ref.ID
	return Forecast{change: change, args: args, did: "Created " + short(domain.Record{Kind: kind, ID: ref.ID, Props: props}.Title(), 40)}, true
}

func createProjects(args, props map[string]any) []string {
	return append([]string{domain.FormatValue(props["projectId"])}, append(parseStringListArg(args["projects"]), strArg(args, "projectId"))...)
}

// parentsOf are the records whose projects a new one gets.
func parentsOf(kind string, props map[string]any) (parents []domain.Ref) {
	for _, link := range captureParents(kind) {
		if id := strings.TrimSpace(domain.FormatValue(props[link[0]])); id != "" {
			parents = append(parents, domain.Ref{Kind: link[1], ID: id})
		}
	}
	return parents
}

// making is a new record with its label and its projects.
func (n shownNow) making(ref domain.Ref, schema domain.NounSchema, props map[string]any, explicit []string, parents []domain.Ref, noProject bool) (optimistic.Change, bool) {
	var projects []string
	if noProject {
		delete(props, "projectId")
	} else if isProjectAssignableKind(ref.Kind) {
		var ok bool
		if projects, ok = n.projects(explicit, parents...); !ok {
			return optimistic.Change{}, false
		}
	}
	if projectnorm.IsSingleProjectKind(ref.Kind) {
		projects = n.oneProject(projects)
	}
	if _, has := schema.PropertySpec("projectId"); len(projects) > 0 && (has || projectnorm.IsSingleProjectKind(ref.Kind)) {
		if id := domain.FormatValue(props["projectId"]); id == "" || projectnorm.IsSingleProjectKind(ref.Kind) {
			props["projectId"] = projects[0]
		}
	}
	if ref.Kind == "task" {
		store.NewTaskText(props)
	}
	if label := schema.EffectiveLabelProp(); props[label] == nil {
		props[label] = domain.Record{Kind: ref.Kind, ID: ref.ID, Props: props}.DerivedLabel()
	}
	change := optimistic.Making(ref, props)
	for _, id := range projects {
		change = change.Link(ref, EdgeInProject, domain.Ref{Kind: "project", ID: id})
	}
	return change, true
}

// oneProject is the one that a task gets when several are named.
func (n shownNow) oneProject(ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	found := make([]domain.Record, 0, len(ids))
	for _, id := range ids {
		if rec, ok := n.Record(domain.Ref{Kind: "project", ID: id}); ok {
			found = append(found, rec)
		}
	}
	winner, ok := projectnorm.PickWinner(found, ids[0])
	if !ok {
		return nil
	}
	return []string{winner.ID}
}

// forecastArchive leaves out what closes a terminal and what is gone for good.
func forecastArchive(now shownNow, args map[string]any) (Forecast, bool) {
	rec, ok := now.named(args)
	if !ok || rec.Kind == "pane" || boolArg(args, "permanent", false) {
		return Forecast{}, false
	}
	set := map[string]any{"archived": true, "archivedAt": now.at.UTC().Format(time.RFC3339)}
	change := optimistic.Setting(rec, set)
	below := now.below(rec)
	for _, sub := range below {
		change = change.Follow(sub, set)
	}
	return Forecast{change: change, args: args, did: "Archived " + short(rec.Title(), 40) + andMore(len(below))}, true
}

// below are the records that are archived together with this one.
func (n shownNow) below(rec domain.Record) []domain.Record {
	var all []domain.Record
	switch {
	case rec.Kind == "lane":
		all = domain.BuildLaneForest(n.List("lane")).PostOrder(rec.ID)
	case rec.Kind == "task" && n.on("task.cascade_archive"):
		all = n.subtasks(rec)
	}
	return slices.DeleteFunc(slices.Clone(all), func(r domain.Record) bool { return r.ID == rec.ID })
}

func forecastRestore(now shownNow, args map[string]any) (Forecast, bool) {
	rec, ok := now.named(args)
	if !ok || rec.Kind == "pane" {
		return Forecast{}, false
	}
	return Forecast{change: optimistic.Setting(rec, map[string]any{"archived": false, "archivedAt": ""}), args: args, did: "Restored " + short(rec.Title(), 40)}, true
}

// forecastRelation leaves out a lane and a pane, which know each other by properties too.
func forecastRelation(adds bool) forecaster {
	return func(now shownNow, args map[string]any) (Forecast, bool) {
		from, to := domain.Ref{Kind: strArg(args, "fromKind"), ID: strArg(args, "fromId")}, domain.Ref{Kind: strArg(args, "toKind"), ID: strArg(args, "toId")}
		edge := strArg(args, "edge")
		start, ok := now.Record(from)
		end, has := now.Record(to)
		lanes := from.Kind == "lane" && to.Kind == "pane" || from.Kind == "pane" && to.Kind == "lane"
		if !ok || !has || edge == "" || lanes || now.linked(from, edge, to) == adds {
			return Forecast{}, false
		}
		if adds {
			return Forecast{change: optimistic.Change{}.Link(from, edge, to), args: args, did: "Linked " + short(start.Title(), 40) + " to " + short(end.Title(), 40)}, true
		}
		return Forecast{change: optimistic.Change{}.Unlink(from, edge, to), args: args, did: "Unlinked " + short(start.Title(), 40) + " from " + short(end.Title(), 40)}, true
	}
}

func (n shownNow) linked(from domain.Ref, edge string, to domain.Ref) bool {
	return slices.ContainsFunc(n.Links(from), func(rel domain.Relation) bool { return rel.From == from && rel.Edge == edge && rel.To == to })
}

// forecastTag also shows the record of a tag that is new.
func forecastTag(adds bool) forecaster {
	return func(now shownNow, args map[string]any) (Forecast, bool) {
		rec, ok := now.named(args)
		tag := domain.NormalizeTagName(strArg(args, "tag"))
		if !ok || tag == "" || domain.HasTagName(rec.MentionedTags(), tag) { // a quoted tag becomes one of the owner
			return Forecast{}, false
		}
		if adds {
			return now.tagged(rec, append(slices.Clone(rec.Tags()), tag), args, "Tagged "+short(rec.Title(), 40)+" with #"+tag)
		}
		tags := slices.DeleteFunc(slices.Clone(rec.Tags()), func(t string) bool { return strings.EqualFold(t, tag) })
		return now.tagged(rec, tags, args, "Removed #"+tag+" from "+short(rec.Title(), 40))
	}
}

func forecastTags(now shownNow, args map[string]any) (Forecast, bool) {
	rec, ok := now.named(args)
	if !ok {
		return Forecast{}, false
	}
	return now.tagged(rec, parseTagListArg(args["tags"]), args, "Changed the tags of "+short(rec.Title(), 40))
}

func (n shownNow) tagged(rec domain.Record, tags []string, args map[string]any, did string) (Forecast, bool) {
	known := n.List("tag")
	var names []string
	made, want := map[domain.Ref]string{}, map[domain.Ref]bool{}
	for _, name := range normalizeUniqueStrings(tags, domain.NormalizeTagName, true) {
		at := slices.IndexFunc(known, func(tg domain.Record) bool {
			return strings.EqualFold(tg.StringProp("name"), name) || strings.EqualFold(tg.ID, name)
		})
		ref := domain.Ref{Kind: "tag", ID: tagSlugID(name)}
		if at >= 0 {
			ref, name = known[at].Ref(), cmp.Or(known[at].StringProp("name"), name)
		} else if _, archived := n.Record(ref); !archived {
			made[ref] = name
		}
		names, want[ref] = append(names, name), true
	}
	slices.Sort(names)
	change := optimistic.Setting(rec, map[string]any{"tags": names})
	for ref, name := range made {
		change = change.Make(ref, map[string]any{"name": name, "color": "pink"})
	}
	for _, rel := range n.Links(rec.Ref()) {
		if rel.Edge == "tagged" && rel.From == rec.Ref() && !want[rel.To] {
			change = change.Unlink(rel.From, rel.Edge, rel.To)
		}
	}
	for ref := range want {
		if !n.linked(rec.Ref(), "tagged", ref) {
			change = change.Link(rec.Ref(), "tagged", ref)
		}
	}
	return Forecast{change: change, args: args, did: did}, true
}

// forecastProject leaves out folders and terminals, which bring something into the project.
func forecastProject(now shownNow, args map[string]any) (Forecast, bool) {
	rec, ok := now.named(args)
	if !ok || rec.Kind == "pane" || rec.Kind == "dir" {
		return Forecast{}, false
	}
	if strArg(args, "add") != "" || strArg(args, "remove") != "" {
		return Forecast{}, false
	}
	ids := parseStringListArg(args["projects"])
	for _, id := range ids {
		if _, ok := now.Record(domain.Ref{Kind: "project", ID: id}); !ok || rec.Kind == "project" && rec.ID == id {
			return Forecast{}, false
		}
	}
	single := projectnorm.IsSingleProjectKind(rec.Kind)
	var change optimistic.Change
	if single {
		ids = now.oneProject(ids)
		change = change.Set(rec, map[string]any{"projectId": strings.Join(ids, "")})
	}
	for _, rel := range now.Links(rec.Ref()) {
		if other := otherEnd(rel, rec.Ref()); rel.Edge == EdgeInProject && other.Kind == "project" && !slices.Contains(ids, other.ID) {
			change = change.Unlink(rel.From, rel.Edge, rel.To)
		}
	}
	for _, id := range ids {
		project := domain.Ref{Kind: "project", ID: id}
		if !now.linked(rec.Ref(), EdgeInProject, project) {
			change = change.Link(rec.Ref(), EdgeInProject, project)
		}
	}
	return Forecast{change: change, args: args, did: "Changed the projects of " + short(rec.Title(), 40)}, true
}

func forecastComment(now shownNow, args map[string]any) (Forecast, bool) {
	draft, err := newComment(args)
	if err != nil {
		return Forecast{}, false
	}
	about, ok := now.Record(draft.target)
	if !ok {
		return Forecast{}, false
	}
	return now.commented(draft, args, "Commented on "+short(about.Title(), 40))
}

func forecastReply(now shownNow, args map[string]any) (Forecast, bool) {
	parent, ok := now.Record(domain.Ref{Kind: "comment", ID: strArg(args, "id")})
	body := strArg(args, "body")
	if !ok || body == "" {
		return Forecast{}, false
	}
	return now.commented(newReply(parent, body), args, "Replied to "+short(parent.Title(), 40))
}

func (n shownNow) commented(draft commentDraft, args map[string]any, did string) (Forecast, bool) {
	ref := domain.Ref{Kind: "comment", ID: domain.NewID("comment")}
	change := optimistic.Making(ref, draft.props(n.Record, strArg(args, "paneId"), args))
	if draft.parentComment != "" {
		change = change.Link(ref, edgeReplyTo, domain.Ref{Kind: "comment", ID: draft.parentComment})
	}
	change = change.Link(ref, edgeCommentOn, draft.target)
	if draft.parentComment == "" && draft.target.Kind == "task" {
		change = change.Link(ref, edgeDirectComment, draft.target)
	}
	args = maps.Clone(args)
	args[newIDArg] = ref.ID
	return Forecast{change: change, args: args, did: did}, true
}
