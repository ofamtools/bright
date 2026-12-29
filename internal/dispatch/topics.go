package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/turntext"
	"ofam.dev/mabuchii/internal/workers"
)

func (d *Dispatcher) dispatchTopic(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	b := topicBook{store: d.store}
	id := domain.Ref{Kind: "topic", ID: strArg(args, "id")}
	turn := strArg(args, "turnId")
	if name := missingTopicArg(actionID, args); name != "" {
		return Result{}, fmt.Errorf("say which one with %s", name)
	}
	var res Result
	var err error
	switch actionID {
	case "topic.list":
		res, err = b.list(ctx, strArg(args, "search"), strArg(args, "paneId"))
	case "topic.turns":
		res, err = b.turns(ctx, id, strArg(args, "paneId"), boolArg(args, "below", true), intArg(args, "limit"))
	case "topic.create":
		res, err = b.create(ctx, args)
	case "topic.rename":
		res, err = b.rename(ctx, id, strArg(args, "title"))
	case "topic.merge":
		res, err = b.merge(ctx, id, domain.Ref{Kind: "topic", ID: strArg(args, "into")})
	case "topic.move":
		res, err = b.move(ctx, id, strArg(args, "under"))
	case "topic.link":
		res, err = b.link(ctx, turn, strArg(args, "topic"), strArg(args, "words"))
	case "topic.unlink":
		res, err = b.unlink(ctx, turn, id, strArg(args, "words"))
	case "topic.change":
		res, err = b.change(ctx, turn, id, strArg(args, "topic"), strArg(args, "words"))
	case "topic.sort":
		if err = d.store.SaveTopicSort(ctx, turn, store.TopicSortAsked, "", time.Now()); err == nil {
			res = Result{Message: "The model sorts it again in the background"}
		}
	case "topic.sort_older":
		res, err = b.sortOlder(ctx, args)
	default:
		res, err = b.status(ctx)
	}
	res.ActionID = actionID
	return res, err
}

// missingTopicArg is a record that an action needs and did not get.
func missingTopicArg(actionID string, args map[string]any) string {
	needs := map[string][]string{
		"topic.turns": {"id"}, "topic.rename": {"id"}, "topic.move": {"id"}, "topic.merge": {"id", "into"},
		"topic.link": {"turnId"}, "topic.sort": {"turnId"}, "topic.unlink": {"turnId", "id"}, "topic.change": {"turnId", "id"},
	}
	for _, name := range needs[actionID] {
		if strArg(args, name) == "" {
			return name
		}
	}
	return ""
}

// topicList is every topic, also the archived ones.
type topicList []domain.Record

func (l topicList) byName(name string) (domain.Record, bool) {
	for _, rec := range l {
		if slices.ContainsFunc(domain.TopicNames(rec), func(has string) bool { return domain.SameTopicName(has, name) }) {
			return rec, true
		}
	}
	return domain.Record{}, false
}

// topicBook reads and changes topics and what is linked to them.
type topicBook struct{ store *store.Store }

func (b topicBook) all(ctx context.Context) (topicList, error) {
	recs, err := b.store.List(ctx, domain.Query{Kind: "topic", IncludeArchived: true})
	return recs, err
}

// links are the links of every turn, the oldest turn first.
func (b topicBook) links(ctx context.Context) ([]domain.TopicLink, map[string]domain.Record, error) {
	rels, err := b.store.RelationsOf(ctx, domain.TopicEdge)
	if err != nil {
		return nil, nil, err
	}
	turns, err := b.store.List(ctx, domain.Query{Kind: "turn", IncludeArchived: true})
	if err != nil {
		return nil, nil, err
	}
	byID := make(map[string]domain.Record, len(turns))
	for _, turn := range turns {
		byID[turn.ID] = turn
	}
	var out []domain.TopicLink
	for _, rel := range rels {
		if link, ok := domain.ReadTopicLink(rel); ok && byID[link.TurnID].ID != "" {
			out = append(out, link)
		}
	}
	slices.SortStableFunc(out, func(a, b domain.TopicLink) int {
		return byID[a.TurnID].CreatedAt.Compare(byID[b.TurnID].CreatedAt)
	})
	return out, byID, nil
}

func (b topicBook) list(ctx context.Context, search, paneID string) (Result, error) {
	recs, err := b.store.List(ctx, domain.Query{Kind: "topic", Search: search})
	if err != nil {
		return Result{}, err
	}
	links, turns, err := b.links(ctx)
	if err != nil {
		return Result{}, err
	}
	rows, titles := make(topicRows, 0, len(recs)), map[string]string{}
	for _, rec := range recs {
		titles[rec.ID] = rec.Title()
	}
	for _, rec := range recs {
		row := topicRow{
			ID: rec.ID, Title: rec.Title(), OtherNames: rec.StringProp("otherNames"),
			Description: rec.StringProp("description"), PartOf: titles[rec.StringProp("parentId")],
		}
		for _, link := range links {
			if link.TopicID == rec.ID && (paneID == "" || turns[link.TurnID].StringProp("paneId") == paneID) {
				row.Exchanges++
				row.Last = turns[link.TurnID].CreatedAt
			}
		}
		if paneID == "" || row.Exchanges > 0 {
			rows = append(rows, row)
		}
	}
	slices.SortStableFunc(rows, func(a, b topicRow) int {
		return cmp.Or(b.Last.Compare(a.Last), cmp.Compare(a.Title, b.Title))
	})
	return Result{Message: fmt.Sprintf("%d topic(s)", len(rows)), Data: rows}, nil
}

func (b topicBook) turns(ctx context.Context, ref domain.Ref, paneID string, below bool, limit int) (Result, error) {
	all, err := b.all(ctx)
	if err != nil {
		return Result{}, err
	}
	wanted := map[string]string{}
	for _, rec := range all {
		if rec.ID == ref.ID || below && all.isBelow(rec.ID, ref.ID) {
			wanted[rec.ID] = rec.Title()
		}
	}
	links, turns, err := b.links(ctx)
	if err != nil {
		return Result{}, err
	}
	links = slices.DeleteFunc(links, func(link domain.TopicLink) bool {
		return wanted[link.TopicID] == "" || paneID != "" && turns[link.TurnID].StringProp("paneId") != paneID
	})
	said := make([]domain.Record, len(links))
	for i, link := range links {
		said[i] = turns[link.TurnID]
	}
	said = turntext.All(ctx, b.store, said)
	rows := saidRows{}
	for i, link := range links {
		turn := said[i]
		row := saidRow{TurnID: turn.ID, PaneID: turn.StringProp("paneId"), At: turn.CreatedAt, Topic: wanted[link.TopicID], By: link.By}
		for _, part := range link.Parts {
			text := domain.TurnText(turn, part.In)
			from, to, ok := part.Find(text)
			if !ok {
				continue
			}
			if part.In == "response" {
				row.Answer = append(row.Answer, text[from:to])
			} else {
				row.Said = append(row.Said, text[from:to])
			}
		}
		if len(row.Said) == 0 {
			row.Said = []string{domain.SaidText(turn)}
		}
		rows = append(rows, row)
	}
	if limit > 0 && len(rows) > limit {
		rows = rows[len(rows)-limit:]
	}
	return Result{Message: fmt.Sprintf("%d exchange(s) about %s", len(rows), wanted[ref.ID]), Data: rows}, nil
}

// isBelow reports whether a topic is a part of another one, at any depth.
func (l topicList) isBelow(id, above string) bool {
	parent := map[string]string{}
	for _, rec := range l {
		parent[rec.ID] = rec.StringProp("parentId")
	}
	for range len(l) {
		if id = parent[id]; id == "" {
			return false
		}
		if id == above {
			return true
		}
	}
	return false
}

func (b topicBook) create(ctx context.Context, args map[string]any) (Result, error) {
	rec, isNew, err := b.ensure(ctx, strArg(args, "title"))
	if err != nil {
		return Result{}, err
	}
	patch := map[string]any{}
	for arg, prop := range map[string]string{"description": "description", "under": "parentId", "projectId": "projectId"} {
		if value := strArg(args, arg); value != "" {
			patch[prop] = value
		}
	}
	if names := strArg(args, "otherNames"); names != "" {
		patch["otherNames"] = domain.AddTopicNames(rec.Title(), rec.StringProp("otherNames"), names)
	}
	if len(patch) > 0 {
		if err := b.mayBeUnder(ctx, rec.ID, strArg(args, "under")); err != nil {
			return Result{}, err
		}
		if rec, err = b.store.Patch(ctx, rec.Ref(), patch); err != nil {
			return Result{}, err
		}
	}
	text := "New topic: "
	if !isNew {
		text = "That topic exists: "
	}
	return Result{Message: text + rec.Title(), Done: rec}, nil
}

// ensure finds a topic by any of its names, or makes it.
func (b topicBook) ensure(ctx context.Context, title string) (domain.Record, bool, error) {
	title = strings.Join(strings.Fields(strings.ReplaceAll(title, ",", " ")), " ")
	if title == "" {
		return domain.Record{}, false, errors.New("a topic needs a name")
	}
	all, err := b.all(ctx)
	if err != nil {
		return domain.Record{}, false, err
	}
	for _, rec := range all {
		if rec.ID == title || slices.ContainsFunc(domain.TopicNames(rec), func(name string) bool { return strings.EqualFold(name, title) }) {
			if rec.BoolProp("archived") {
				rec, err = b.store.Unarchive(ctx, rec.Ref())
			}
			return rec, false, err
		}
	}
	rec, err := b.store.Create(ctx, "topic", "", map[string]any{"title": title, "madeBy": domain.TopicByOwner, "color": workers.TopicColor(title)})
	return rec, true, err
}

func (b topicBook) rename(ctx context.Context, ref domain.Ref, title string) (Result, error) {
	title = strings.Join(strings.Fields(strings.ReplaceAll(title, ",", " ")), " ")
	all, err := b.all(ctx)
	if err != nil {
		return Result{}, err
	}
	for _, rec := range all {
		if rec.ID != ref.ID && strings.EqualFold(rec.Title(), title) {
			return Result{}, fmt.Errorf("another topic is called %s; merge them instead", rec.Title())
		}
	}
	old, err := b.store.Get(ctx, ref)
	if err != nil {
		return Result{}, err
	}
	rec, err := b.store.Patch(ctx, ref, map[string]any{"title": title}) // the store keeps the old name
	return Result{Message: fmt.Sprintf("%s is now called %s", old.Title(), title), Done: rec}, err
}

func (b topicBook) merge(ctx context.Context, from, into domain.Ref) (Result, error) {
	if from == into {
		return Result{}, errors.New("a topic cannot be merged into itself")
	}
	gone, err := b.store.Get(ctx, from)
	if err != nil {
		return Result{}, err
	}
	stays, err := b.store.Get(ctx, into)
	if err != nil {
		return Result{}, err
	}
	all, err := b.all(ctx)
	if err != nil {
		return Result{}, err
	}
	patch := map[string]any{
		"otherNames": domain.AddTopicNames(stays.Title(), stays.StringProp("otherNames"), domain.TopicNames(gone)...),
		"mergedFrom": domain.AddTopicNames("", stays.StringProp("mergedFrom"), gone.ID, gone.StringProp("mergedFrom")),
	}
	if all.isBelow(stays.ID, gone.ID) { // it takes the place of the one that goes
		patch["parentId"] = gone.StringProp("parentId")
	}
	if stays, err = b.store.Patch(ctx, into, patch); err != nil {
		return Result{}, err
	}
	for _, rec := range all {
		if rec.StringProp("parentId") == gone.ID && rec.ID != stays.ID {
			if _, err := b.store.Patch(ctx, rec.Ref(), map[string]any{"parentId": stays.ID}); err != nil {
				return Result{}, err
			}
		}
	}
	rels, err := b.store.Related(ctx, from, "")
	if err != nil {
		return Result{}, err
	}
	moved := 0
	for _, rel := range rels {
		if auto, _ := rel.Meta["auto"].(bool); auto {
			continue // it follows from a property
		}
		n, err := b.moveLink(ctx, rel, from, into)
		if err != nil {
			return Result{}, err
		}
		moved += n
	}
	// Deleting it last keeps its links in the history, so undo brings all of them back.
	if err := b.store.Delete(ctx, from); err != nil {
		return Result{}, err
	}
	return Result{Message: fmt.Sprintf("Merged %s into %s, with %d exchange(s)", gone.Title(), stays.Title(), moved), Done: stays}, nil
}

// moveLink copies a relation to the topic that stays. It counts the exchanges.
func (b topicBook) moveLink(ctx context.Context, rel domain.Relation, from, into domain.Ref) (int, error) {
	link, isTurn := domain.ReadTopicLink(rel)
	if isTurn {
		if old, has := workers.TopicLink(ctx, b.store, link.TurnID, into.ID); has {
			by := link.By
			if link = old.With(link.Parts); by != domain.TopicByModel {
				link.By = by
			}
		}
		rel.Meta = link.Meta()
	}
	if rel.From == from {
		rel.From = into
	}
	if rel.To == from {
		rel.To = into
	}
	if rel.From == rel.To {
		return 0, nil
	}
	_, err := b.store.Relate(ctx, rel.From, rel.Edge, rel.To, rel.Meta)
	if isTurn {
		return 1, err
	}
	return 0, err
}

func (b topicBook) mayBeUnder(ctx context.Context, id, under string) error {
	all, err := b.all(ctx)
	if err == nil && under != "" && (id == under || all.isBelow(under, id)) {
		err = errors.New("a topic cannot be a part of itself")
	}
	return err
}

func (b topicBook) move(ctx context.Context, ref domain.Ref, under string) (Result, error) {
	if err := b.mayBeUnder(ctx, ref.ID, under); err != nil {
		return Result{}, err
	}
	rec, err := b.store.Patch(ctx, ref, map[string]any{"parentId": under})
	if err != nil {
		return Result{}, err
	}
	text := rec.Title() + " stands alone now"
	if above, err := b.store.Get(ctx, domain.Ref{Kind: "topic", ID: under}); err == nil {
		text = rec.Title() + " is part of " + above.Title() + " now"
	}
	return Result{Message: text, Done: rec}, nil
}

func (b topicBook) link(ctx context.Context, turnID, name, words string) (Result, error) {
	turn, err := b.store.Get(ctx, domain.Ref{Kind: "turn", ID: turnID})
	if err != nil {
		return Result{}, err
	}
	var parts []domain.TopicPart
	if words != "" {
		text := domain.TurnText(turntext.Whole(ctx, b.store, turn), "prompt")
		from, to, ok := domain.FindWords(text, words, 0)
		if !ok {
			return Result{}, errors.New("these words are not in the text")
		}
		parts = []domain.TopicPart{domain.NewTopicPart("prompt", text, from, to)}
	}
	return b.save(ctx, turn, name, parts)
}

// save links by hand. What the model linked to the same topic becomes a link by hand, too.
func (b topicBook) save(ctx context.Context, turn domain.Record, name string, parts []domain.TopicPart) (Result, error) {
	topic, _, err := b.ensure(ctx, name)
	if err != nil {
		return Result{}, err
	}
	link := domain.TopicLink{Parts: parts}
	old, has := workers.TopicLink(ctx, b.store, turn.ID, topic.ID)
	if has {
		link = old.With(parts)
	}
	link.By = domain.TopicByOwner
	if has && old.Same(link) {
		return Result{Message: "It is linked to " + topic.Title() + " already"}, nil
	}
	rel, err := b.store.Relate(ctx, turn.Ref(), domain.TopicEdge, topic.Ref(), link.Meta())
	return Result{Message: "Linked to " + topic.Title(), Done: rel}, err
}

// takeOff removes a link, or the parts of it that hold the words, and returns these parts.
func (b topicBook) takeOff(ctx context.Context, turn domain.Record, topic domain.Record, words string) ([]domain.TopicPart, error) {
	link, has := workers.TopicLink(ctx, b.store, turn.ID, topic.ID)
	if !has {
		return nil, fmt.Errorf("this exchange is not linked to %s", topic.Title())
	}
	if words != "" {
		turn = turntext.Whole(ctx, b.store, turn)
	}
	var off, keep []domain.TopicPart
	for _, part := range link.Parts {
		if words == "" || partHolds(turn, part, words) {
			off = append(off, part)
		} else {
			keep = append(keep, part)
		}
	}
	if words != "" && len(off) == 0 {
		return nil, fmt.Errorf("no part with these words is linked to %s", topic.Title())
	}
	if len(keep) == 0 {
		return off, b.store.Unrelate(ctx, turn.Ref(), domain.TopicEdge, topic.Ref())
	}
	link.By, link.Parts = domain.TopicByOwner, keep
	_, err := b.store.Relate(ctx, turn.Ref(), domain.TopicEdge, topic.Ref(), link.Meta())
	return off, err
}

func partHolds(turn domain.Record, part domain.TopicPart, words string) bool {
	text := domain.TurnText(turn, part.In)
	from, to, ok := part.Find(text)
	if ok {
		_, _, ok = domain.FindWords(text[from:to], words, 0)
	}
	return ok
}

func (b topicBook) unlink(ctx context.Context, turnID string, ref domain.Ref, words string) (Result, error) {
	turn, err := b.store.Get(ctx, domain.Ref{Kind: "turn", ID: turnID})
	if err != nil {
		return Result{}, err
	}
	topic, err := b.store.Get(ctx, ref)
	if err != nil {
		return Result{}, err
	}
	if _, err := b.takeOff(ctx, turn, topic, words); err != nil {
		return Result{}, err
	}
	return Result{Message: "It is not about " + topic.Title()}, nil
}

func (b topicBook) change(ctx context.Context, turnID string, ref domain.Ref, name, words string) (Result, error) {
	turn, err := b.store.Get(ctx, domain.Ref{Kind: "turn", ID: turnID})
	if err != nil {
		return Result{}, err
	}
	topic, err := b.store.Get(ctx, ref)
	if err != nil {
		return Result{}, err
	}
	if right, _, err := b.ensure(ctx, name); err != nil {
		return Result{}, err
	} else if right.ID == topic.ID {
		return Result{Message: "It is linked to " + topic.Title() + " already"}, nil
	}
	parts, err := b.takeOff(ctx, turn, topic, words)
	if err != nil {
		return Result{}, err
	}
	return b.save(ctx, turn, name, parts)
}

func (b topicBook) sortOlder(ctx context.Context, args map[string]any) (Result, error) {
	if boolArg(args, "stop", false) {
		n, err := b.store.DropAskedTopicSorts(ctx)
		return Result{Message: fmt.Sprintf("%d exchange(s) do not wait any more", n)}, err
	}
	since := time.Time{}
	if days := intArg(args, "days"); days > 0 {
		since = time.Now().AddDate(0, 0, -days)
	}
	older, err := b.store.TurnsNotSorted(ctx, since, max(1, intArg(args, "limit")))
	if err != nil {
		return Result{}, err
	}
	pane := strArg(args, "paneId")
	older = slices.DeleteFunc(older, func(turn domain.Record) bool {
		return pane != "" && turn.StringProp("paneId") != pane || domain.UnfinishedStatus(turn.StringProp("status")) ||
			turn.BoolProp("archived") || domain.SaidText(turn) == ""
	})
	calls, perHour := workers.TopicCallsFor(older), workers.TopicCallsPerHour(ctx, b.store)
	plan := fmt.Sprintf("%d older exchange(s), about %d model call(s)", len(older), calls)
	if perHour > 0 && calls > perHour {
		plan += fmt.Sprintf(", about %d hours at %d calls per hour", (calls+perHour-1)/perHour, perHour)
	}
	data := map[string]any{"exchanges": len(older), "calls": calls, "callsPerHour": perHour}
	if len(older) == 0 || !boolArg(args, "run", false) {
		return Result{Message: plan + ". Nothing was sent; run does it.", Data: data}, nil
	}
	for _, turn := range older {
		if err := b.store.SaveTopicSort(ctx, turn.ID, store.TopicSortAsked, "", time.Now()); err != nil {
			return Result{}, err
		}
	}
	return Result{Message: plan + ". They are sorted in the background; topic status shows how far it is.", Done: data}, nil
}

func (b topicBook) status(ctx context.Context) (Result, error) {
	now := time.Now()
	hour, err := b.store.TopicCallsSince(ctx, now.Add(-time.Hour))
	if err != nil {
		return Result{}, err
	}
	day, err := b.store.TopicCallsSince(ctx, now.Add(-24*time.Hour))
	if err != nil {
		return Result{}, err
	}
	asked, err := b.store.CountAskedTopicSorts(ctx)
	if err != nil {
		return Result{}, err
	}
	on := settingBool(ctx, b.store, domain.TopicsSetting, false)
	text := "Sorting by topic is on"
	if !on {
		text = "Sorting by topic is off"
	}
	text += fmt.Sprintf(" · %d older exchange(s) wait · %d of %d calls this hour · %d exchange(s) in %d calls today, $%.2f at API prices",
		asked, hour.Calls, workers.TopicCallsPerHour(ctx, b.store), day.Turns, day.Calls, day.Cost)
	if day.LastNote != "" {
		text += " · last problem: " + day.LastNote
	}
	return Result{Message: text, Data: map[string]any{"on": on, "olderWaiting": asked, "lastHour": hour, "lastDay": day}}, nil
}
