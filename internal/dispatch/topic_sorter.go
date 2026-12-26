package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"bright/internal/catalog"
	"bright/internal/domain"
	"bright/internal/store"
	"bright/internal/topics"
	"bright/internal/turntext"
)

const (
	sortTopicsEvery = 3 * time.Second
	// sortQuiet is how long a finished turn must stay unchanged before it is sorted.
	sortQuiet = 20 * time.Second
	// One call takes several exchanges when many wait, but not more text than this.
	sortBundle      = 6
	sortBundleBytes = 20000
	sortTime        = 90 * time.Second
	sortRest        = 10 * time.Minute
	// topicsAsked is how many existing topics the model chooses from.
	topicsAsked = 120
	// turnsEarlier is how many turns before the last one tell the model what else was spoken of.
	turnsEarlier = 5
)

// topicSorter links finished turns to topics. It runs beside the courier, in the process that
// has the panes, in its own goroutine: nothing waits for it.
type topicSorter struct {
	d     *Dispatcher
	store *store.Store
	ask   func(ctx context.Context, input string, call aiCall) (string, error)
	life  context.Context
	end   context.CancelFunc
	done  chan struct{}
	rests time.Time // until then the model is not asked again, because it had a problem
	texts map[string]readTurn
}

// readTurn is a turn that waits, with its whole texts, and when the record was changed last.
type readTurn struct {
	turn domain.Record
	of   time.Time
}

func newTopicSorter(d *Dispatcher, st *store.Store) *topicSorter {
	life, end := context.WithCancel(store.Automatic(context.Background()))
	return &topicSorter{d: d, store: st, ask: d.askForTopics, life: life, end: end, done: make(chan struct{})}
}

func (t *topicSorter) start() { go t.run() }

func (t *topicSorter) stop() {
	t.end()
	<-t.done
}

func (t *topicSorter) run() {
	defer close(t.done)
	tick := time.NewTicker(sortTopicsEvery)
	defer tick.Stop()
	for {
		select {
		case <-t.life.Done():
			return
		case <-tick.C:
			_, _ = t.round(t.life, time.Now())
		}
	}
}

// round sorts the turns that wait, at most one bundle. It says how many it took.
func (t *topicSorter) round(ctx context.Context, now time.Time) (int, error) {
	if now.Before(t.rests) {
		return 0, nil
	}
	since := now // with the setting off, only what was asked for
	if setting, err := t.store.Get(ctx, domain.Ref{Kind: "setting", ID: domain.TopicsSetting}); err != nil {
		return 0, err
	} else if setting.BoolProp("value") {
		since = setting.UpdatedAt
	}
	waiting, err := t.store.TurnsToSort(ctx, since, now, 10*sortBundle)
	if err != nil || len(waiting) == 0 {
		return 0, err
	}
	bundle := t.bundle(ctx, t.whole(ctx, waiting, now), now)
	if len(bundle) == 0 {
		return 0, nil
	}
	calls, err := t.store.TopicCallsSince(ctx, now.Add(-time.Hour))
	if err != nil || calls.Calls >= topicCallsPerHour(ctx, t.store) {
		return 0, err
	}
	return len(bundle), t.sort(ctx, bundle)
}

func topicCallsPerHour(ctx context.Context, st *store.Store) int {
	rec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: domain.TopicsPerHourSetting})
	if err != nil {
		return 0
	}
	return rec.IntProp("value")
}

// mayBeSorted reports whether a turn is finished and its texts will not change any more. Texts
// off the screen, and a turn that does not say, count when they stayed the same for a while.
func mayBeSorted(turn domain.Record, now time.Time) bool {
	if domain.TurnIsWhole(turn) {
		return true
	}
	return turn.StringProp(domain.TextStateProp) != domain.TextOpen &&
		!domain.UnfinishedStatus(turn.StringProp("status")) && now.Sub(turn.UpdatedAt) >= sortQuiet
}

// topicTexts are the texts that the model sorts. A message sent while the agent was at work
// has the answer of the turn that started the work, so its own answer is left out.
func topicTexts(turn domain.Record) (prompt, answer string) {
	prompt, answer = domain.TurnTexts(turn)
	if turn.StringProp("answeredWith") != "" {
		answer = ""
	}
	return prompt, answer
}

// whole gives the turns that may be sorted the texts that the pages show. A turn can wait for
// an hour, so its texts are kept until it is sorted, and no file is read again each round.
func (t *topicSorter) whole(ctx context.Context, waiting []domain.Record, now time.Time) []domain.Record {
	out, kept := slices.Clone(waiting), map[string]readTurn{}
	var ask []domain.Record
	var at []int
	for i, turn := range waiting {
		have, ok := t.texts[turn.ID]
		switch {
		case !mayBeSorted(turn, now) || turn.BoolProp("archived") || !turntext.Missing(turn):
		case ok && have.of.Equal(turn.UpdatedAt):
			out[i], kept[turn.ID] = have.turn, have
		default:
			ask, at = append(ask, turn), append(at, i)
		}
	}
	for n, turn := range turntext.ReadAll(ctx, t.store, ask) {
		out[at[n]], kept[turn.ID] = turn, readTurn{turn: turn, of: ask[n].UpdatedAt}
	}
	t.texts = kept
	return out
}

// bundle takes the turns for one call. Turns that need no model are done here. A pane whose
// turn is not finished waits, so its later turns do not overtake it.
func (t *topicSorter) bundle(ctx context.Context, waiting []domain.Record, now time.Time) []domain.Record {
	var out []domain.Record
	size := 0
	blocked := map[string]bool{}
	for _, turn := range waiting {
		pane := turn.StringProp("paneId")
		text := domain.SaidText(turn)
		switch {
		case blocked[pane] && pane != "":
			continue
		case !mayBeSorted(turn, now):
			blocked[pane] = true
			continue
		case text == "" || turn.BoolProp("archived"):
			_ = t.store.SaveTopicSort(ctx, turn.ID, store.TopicSortDone, "no text", now)
			continue
		case topics.OnlyOkay(text) && !blocked[pane+" taken"]:
			t.apply(ctx, turn, topics.Sorted{Same: true}, nil)
			continue
		}
		more := topicBytes(turn)
		if len(out) > 0 && size+more > sortBundleBytes {
			break
		}
		size += more
		blocked[pane+" taken"] = true
		if out = append(out, turn); len(out) == sortBundle {
			break
		}
	}
	return out
}

// topicBytes is about how much of a turn the model gets.
func topicBytes(turn domain.Record) int {
	prompt, answer := topicTexts(turn)
	return min(len(prompt), 6000) + min(len(answer), 4000)
}

// topicCallsFor is about how many calls it takes to sort these turns.
func topicCallsFor(turns []domain.Record) int {
	calls, n, size := 0, 0, 0
	for _, turn := range turns {
		if topics.OnlyOkay(domain.SaidText(turn)) {
			continue
		}
		more := topicBytes(turn)
		if n == 0 || n == sortBundle || size+more > sortBundleBytes {
			calls, n, size = calls+1, 0, 0
		}
		n, size = n+1, size+more
	}
	return calls
}

// sort asks the model once about these turns, and stores what it finds.
func (t *topicSorter) sort(ctx context.Context, turns []domain.Record) error {
	exchanges := make([]topics.Exchange, len(turns))
	for i, turn := range turns {
		exchanges[i] = t.exchange(ctx, turns, i)
		exchanges[i].Text, exchanges[i].Answer = topicTexts(turn)
	}
	known := t.known(ctx, turns)
	var reply topics.Reply
	output, err := t.ask(ctx, topics.Input(known, exchanges), t.call(ctx, turns, func(output string) (string, error) {
		_, err := topics.Parse(output, known, exchanges)
		return "sorted " + turnsWord(len(turns)), err
	}))
	if err == nil {
		reply, err = topics.Parse(output, known, exchanges)
	}
	if ctx.Err() != nil {
		return ctx.Err() // Bright stops; the turns go on waiting
	}
	note, now := "", time.Now()
	if domain.IsOffLimits(err) {
		t.rests = now.Add(blockedRest)
		return err // the turns go on waiting
	}
	if err != nil {
		note = err.Error()
	}
	if saveErr := t.store.SaveTopicCall(ctx, len(turns), reply.Cost, note, now); saveErr != nil {
		return saveErr // without the count there is no limit
	}
	if errors.Is(err, topics.ErrNoAnswer) {
		t.rests = now.Add(sortRest) // the turns go on waiting
		return err
	}
	made := map[*topics.New]string{}
	for i, turn := range turns {
		if errors.Is(err, errAIStopped) {
			_ = t.store.SaveTopicSort(ctx, turn.ID, store.TopicSortDone, note, now) // and not tried again
			continue
		}
		if err == nil && reply.Sorted[i].Missing {
			_ = t.store.SaveTopicSort(ctx, turn.ID, store.TopicSortFailed, "the model left it out", now)
			continue
		}
		if err != nil {
			_ = t.store.SaveTopicSort(ctx, turn.ID, store.TopicSortFailed, note, now)
			continue
		}
		t.apply(ctx, turn, reply.Sorted[i], made)
	}
	return err
}

// call says which turns a question is about.
func (t *topicSorter) call(ctx context.Context, turns []domain.Record, read func(string) (string, error)) aiCall {
	call := aiCall{kind: domain.AITopics, read: func(resp AgentSummaryResponse) (string, error) { return read(resp.Stdout) }}
	var panes []string
	for _, turn := range turns {
		call.refs = append(call.refs, turn.Ref())
		if pane := turn.StringProp("paneId"); pane != "" && !slices.Contains(panes, pane) {
			panes = append(panes, pane)
		}
	}
	call.about = turnsWord(len(turns))
	switch len(panes) {
	case 0:
	case 1:
		call.about = inPane(ctx, t.store, call.about, panes[0])
	default:
		call.about += fmt.Sprintf(" in %d panes", len(panes))
	}
	return call
}

func turnsWord(n int) string {
	if n == 1 {
		return "a turn"
	}
	return fmt.Sprintf("%d turns", n)
}

// exchange is what was spoken of before a turn: in the turn before it, and in a few before that.
func (t *topicSorter) exchange(ctx context.Context, turns []domain.Record, i int) topics.Exchange {
	before := t.before(ctx, turns[i])
	if len(before) == 0 {
		return topics.Exchange{}
	}
	var ex topics.Exchange
	for _, turn := range before[1:min(len(before), 1+turnsEarlier)] {
		for _, link := range topicLinksOf(ctx, t.store, turn.ID) {
			if !slices.Contains(ex.Earlier, link.TopicID) {
				ex.Earlier = append(ex.Earlier, link.TopicID)
			}
		}
	}
	if at := slices.IndexFunc(turns[:i], func(r domain.Record) bool { return r.ID == before[0].ID }); at >= 0 {
		ex.BeforeAt = at + 1
		return ex
	}
	ex.BeforeText = domain.SaidText(turntext.Whole(ctx, t.store, before[0]))
	for _, link := range topicLinksOf(ctx, t.store, before[0].ID) {
		ex.Before = append(ex.Before, link.TopicID)
	}
	return ex
}

// before are the turns before this one in its pane, the last one first.
func (t *topicSorter) before(ctx context.Context, turn domain.Record) []domain.Record {
	pane := turn.StringProp("paneId")
	if pane == "" {
		return nil
	}
	out := slices.DeleteFunc(listByPane(ctx, t.store, "turn", pane), func(other domain.Record) bool {
		return !other.CreatedAt.Before(turn.CreatedAt)
	})
	slices.SortFunc(out, func(a, b domain.Record) int { return b.CreatedAt.Compare(a.CreatedAt) })
	return out
}

// known are the topics that the model may choose from: those whose words are in the texts or
// that belong to the same project first, then the ones changed last.
func (t *topicSorter) known(ctx context.Context, turns []domain.Record) []topics.Topic {
	var text strings.Builder
	projects := map[string]bool{}
	for _, turn := range turns {
		text.WriteString(strings.ToLower(domain.TurnText(turn, "prompt")) + " ")
		projects[t.project(ctx, turn)] = true
	}
	delete(projects, "")
	recs := listKind(ctx, t.store, "topic") // the last changed first
	rank := make(map[string]int, len(recs))
	for _, rec := range recs {
		n := 0
		if projects[rec.StringProp("projectId")] {
			n = 2
		}
		for _, name := range domain.TopicNames(rec) {
			for word := range strings.FieldsSeq(strings.ToLower(name)) {
				if len(word) > 3 && strings.Contains(text.String(), word) {
					n = max(n, 3)
				}
			}
		}
		rank[rec.ID] = n
	}
	slices.SortStableFunc(recs, func(a, b domain.Record) int { return cmp.Compare(rank[b.ID], rank[a.ID]) })
	var out []topics.Topic
	for _, rec := range recs[:min(len(recs), topicsAsked)] {
		out = append(out, topics.Topic{
			ID: rec.ID, Title: rec.Title(), Others: rec.StringProp("otherNames"),
			About: rec.StringProp("description"), ParentID: rec.StringProp("parentId"),
		})
	}
	return out
}

func (t *topicSorter) project(ctx context.Context, turn domain.Record) string {
	id, _ := projectForRefs(ctx, t.store, turn.Ref(), domain.Ref{Kind: "pane", ID: turn.StringProp("paneId")}, domain.Ref{Kind: "task", ID: turn.StringProp("taskId")})
	return id
}

// apply stores what was found for a turn. It leaves every link alone that was made by hand,
// and does not bring back one that was taken off.
func (t *topicSorter) apply(ctx context.Context, turn domain.Record, found topics.Sorted, made map[*topics.New]string) {
	byHand, earlier := map[string]bool{}, map[string]domain.TopicLink{}
	for _, link := range topicLinksOf(ctx, t.store, turn.ID) {
		if link.By == domain.TopicByModel {
			earlier[link.TopicID] = link
		} else {
			byHand[link.TopicID] = true
		}
	}
	off, err := t.store.TopicsTakenOff(ctx, turn.ID)
	if err != nil {
		return
	}
	all := t.topics(ctx)
	choices := found.Choices
	if found.Same {
		if before := t.before(ctx, turn); len(before) > 0 {
			for _, link := range topicLinksOf(ctx, t.store, before[0].ID) {
				choices = append(choices, topics.Choice{TopicID: link.TopicID})
			}
		}
	}
	links := map[string]domain.TopicLink{}
	for _, c := range choices {
		topic, ok := all.named(c)
		if !ok && c.New != nil {
			topic, ok = t.create(ctx, c.New, turn, made)
		}
		if !ok || topic.BoolProp("archived") || byHand[topic.ID] || slices.ContainsFunc(off, func(id string) bool { return id == topic.ID || mergedInto(topic, id) }) {
			continue
		}
		link := domain.TopicLink{By: domain.TopicByModel, Parts: c.Parts}
		if old, has := links[topic.ID]; has {
			link = old.With(c.Parts)
		}
		links[topic.ID] = link
	}
	t.write(ctx, turn, earlier, links)
	note := ""
	if len(links) == 0 {
		note = "no topic"
	}
	_ = t.store.SaveTopicSort(ctx, turn.ID, store.TopicSortDone, note, time.Now())
}

// write keeps the links that did not change, so each link is written once.
func (t *topicSorter) write(ctx context.Context, turn domain.Record, earlier, links map[string]domain.TopicLink) {
	for id := range earlier {
		if _, stays := links[id]; !stays {
			_ = t.store.Unrelate(ctx, turn.Ref(), domain.TopicEdge, domain.Ref{Kind: "topic", ID: id})
		}
	}
	for id, link := range links {
		if old, has := earlier[id]; !has || !old.Same(link) {
			_, _ = t.store.Relate(ctx, turn.Ref(), domain.TopicEdge, domain.Ref{Kind: "topic", ID: id}, link.Meta())
		}
	}
}

// create makes a proposed topic, unless one of that name was deleted: then nobody wants it.
func (t *topicSorter) create(ctx context.Context, n *topics.New, turn domain.Record, made map[*topics.New]string) (domain.Record, bool) {
	if id := made[n]; id != "" {
		rec, err := t.store.Get(ctx, domain.Ref{Kind: "topic", ID: id})
		return rec, err == nil
	}
	gone, err := t.store.DeletedTopicNames(ctx)
	if err != nil || slices.ContainsFunc(gone, func(name string) bool { return domain.SameTopicName(name, n.Title) }) {
		return domain.Record{}, false
	}
	props := map[string]any{"title": n.Title, "description": n.About, "madeBy": domain.TopicByModel, "color": topicColor(n.Title)}
	if n.ParentID != "" {
		if _, err := t.store.Get(ctx, domain.Ref{Kind: "topic", ID: n.ParentID}); err == nil {
			props["parentId"] = n.ParentID
		}
	}
	if project := t.project(ctx, turn); project != "" {
		props["projectId"] = project
	}
	rec, err := t.store.Create(ctx, "topic", "", props)
	if err != nil {
		return domain.Record{}, false
	}
	if made != nil {
		made[n] = rec.ID
	}
	return rec, true
}

// topicList is every topic, also the archived ones.
type topicList []domain.Record

func (t *topicSorter) topics(ctx context.Context) topicList {
	recs, _ := t.store.List(ctx, domain.Query{Kind: "topic", IncludeArchived: true})
	return recs
}

// named finds the topic that a choice means, also after a merge or a rename in the meantime.
func (l topicList) named(c topics.Choice) (domain.Record, bool) {
	for _, means := range []func(domain.Record, string) bool{func(rec domain.Record, id string) bool { return rec.ID == id }, mergedInto} {
		for _, rec := range l {
			if c.TopicID != "" && means(rec, c.TopicID) {
				return rec, true
			}
		}
	}
	if c.New == nil {
		return domain.Record{}, false
	}
	return l.byName(c.New.Title)
}

func (l topicList) byName(name string) (domain.Record, bool) {
	for _, rec := range l {
		if slices.ContainsFunc(domain.TopicNames(rec), func(has string) bool { return domain.SameTopicName(has, name) }) {
			return rec, true
		}
	}
	return domain.Record{}, false
}

func mergedInto(topic domain.Record, id string) bool {
	return slices.Contains(domain.SplitTopicNames(topic.StringProp("mergedFrom")), id)
}

func topicColor(title string) string {
	colors := catalog.ProjectAutoColors()
	sum := 0
	for _, r := range title {
		sum = sum*31 + int(r)
	}
	return colors[uint(sum)%uint(len(colors))]
}

func topicLinksOf(ctx context.Context, st *store.Store, turnID string) []domain.TopicLink {
	rels, _ := st.Related(ctx, domain.Ref{Kind: "turn", ID: turnID}, domain.TopicEdge)
	var out []domain.TopicLink
	for _, rel := range rels {
		if link, ok := domain.ReadTopicLink(rel); ok && link.TurnID == turnID {
			out = append(out, link)
		}
	}
	return out
}

func topicLink(ctx context.Context, st *store.Store, turnID, topicID string) (domain.TopicLink, bool) {
	links := topicLinksOf(ctx, st, turnID)
	if i := slices.IndexFunc(links, func(l domain.TopicLink) bool { return l.TopicID == topicID }); i >= 0 {
		return links[i], true
	}
	return domain.TopicLink{}, false
}

// askForTopics asks a program like the message checker: without tools, settings or memory, as
// far as it can do that, and in an empty place.
func (d *Dispatcher) askForTopics(ctx context.Context, input string, call aiCall) (string, error) {
	resp, err := askAI(ctx, d.store, nil, d.topicRequest(ctx, input), call)
	if errors.Is(err, errAIStopped) || domain.IsOffLimits(err) {
		return "", err
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "", errors.New("the model did not answer in time")
	}
	if err != nil {
		return "", fmt.Errorf("%w: %s", topics.ErrNoAnswer, domain.FirstLine(domain.HideLikelySecrets(err.Error())))
	}
	return resp.Stdout, nil
}

func (d *Dispatcher) topicRequest(ctx context.Context, input string) AgentSummaryRequest {
	return AgentSummaryRequest{
		Scope: "topics", Harness: d.settingText(ctx, domain.TopicsHarnessSetting), Model: d.settingText(ctx, domain.TopicsModelSetting),
		System: topics.System, Prompt: input, Cwd: os.TempDir(), Timeout: sortTime,
	}
}
