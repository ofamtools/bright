package signals

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"time"

	"bright/internal/domain"
	"bright/internal/store"
	"bright/internal/transcript"
)

// FillReport says what a fill found and did, in numbers only.
type FillReport struct {
	Written       bool           `json:"written"`
	Turns         int            `json:"turns"`
	Shell         int            `json:"shell"`         // commands in a shell; nobody saves those
	Found         int            `json:"found"`         // turns that are in a saved conversation
	Improved      int            `json:"improved"`      // of those, the ones that get another text
	Prompts       int            `json:"prompts"`       // prompts that change
	Answers       int            `json:"answers"`       // answers that change
	Longer        int            `json:"longer"`        // of those, the ones that get longer
	NotFound      int            `json:"notFound"`      // agent turns in no conversation on disk
	Unclear       int            `json:"unclear"`       // fit two conversations equally well
	Added         int            `json:"added"`         // exchanges that had no turn
	Conversations int            `json:"conversations"` // files read
	ByTool        map[string]int `json:"foundByTool"`
	AddedByTool   map[string]int `json:"addedByTool"`
	Failed        int            `json:"failed,omitempty"`
}

// talkFile is one conversation with its exchanges.
type talkFile struct {
	id  talkID
	all []transcript.Exchange
}

// talkPlace is an exchange of a conversation, by their places in lists.
type talkPlace struct{ talk, exchange int }

// fillFit is one way to put an old turn and an exchange together.
type fillFit struct {
	turn  int
	place talkPlace
	rank  float64
	apart time.Duration
}

// filler finds the exchanges of all turns of a database.
type filler struct {
	turns []domain.Record
	panes map[string]domain.Record
	talks []talkFile
	pairs map[talkPlace]int // the turn of an exchange
	taken map[int]bool
	owner map[int]map[string]bool // the panes of a conversation
	vague map[int]bool
}

// FillTurns gives the turns of a database the whole texts from the conversations on disk,
// and adds the exchanges that have no turn. Without write it only counts.
func FillTurns(ctx context.Context, st *store.Store, home string, write bool) (FillReport, error) {
	f, err := newFiller(ctx, st, home)
	if err != nil {
		return FillReport{}, err
	}
	return f.fill(ctx, NewExtractor(st), write), nil
}

func (f *filler) fill(ctx context.Context, out *Extractor, write bool) FillReport {
	f.pairUp()
	rep := FillReport{Written: write, Turns: len(f.turns), Conversations: len(f.talks), ByTool: map[string]int{}, AddedByTool: map[string]int{}}
	f.countLeft(&rep)
	for i, talk := range f.talks {
		made := map[string]string{} // the turn of each exchange, for the prompts that joined it
		for j, x := range talk.all {
			with := made[x.With()]
			if turn, ok := f.pairs[talkPlace{i, j}]; ok {
				made[x.ID()] = f.turns[turn].ID
				f.improve(ctx, out, &rep, f.turns[turn], x, talk.id, with, write)
				continue
			}
			pane, ok := f.paneFor(i, j)
			if !ok || x.Local() || !x.Done() || f.isCopy(i, j) {
				continue
			}
			rep.Added++
			rep.AddedByTool[talk.id.tool]++
			if !write {
				continue
			}
			rec, err := out.addTurn(store.Automatic(ctx), pane, x, talk.id, with)
			if err != nil {
				rep.Failed++
				continue
			}
			made[x.ID()] = rec.ID
		}
	}
	return rep
}

func newFiller(ctx context.Context, st *store.Store, home string) (*filler, error) {
	turns, err := st.List(ctx, domain.Query{Kind: "turn", IncludeArchived: true})
	if err != nil {
		return nil, err
	}
	panes, err := st.List(ctx, domain.Query{Kind: "pane", IncludeArchived: true})
	if err != nil {
		return nil, err
	}
	f := &filler{
		turns: turns, panes: map[string]domain.Record{}, pairs: map[talkPlace]int{},
		taken: map[int]bool{}, owner: map[int]map[string]bool{}, vague: map[int]bool{},
	}
	for _, p := range panes {
		f.panes[p.ID] = p
	}
	if len(turns) == 0 {
		return f, nil
	}
	oldest := slices.MinFunc(turns, func(a, b domain.Record) int { return a.CreatedAt.Compare(b.CreatedAt) }).CreatedAt
	for _, tool := range []string{"claude", "codex", "antigravity", "omp"} {
		for _, path := range transcript.Find(home, tool, oldest) {
			f.read(tool, path, oldest)
		}
	}
	return f, nil
}

func (f *filler) read(tool, path string, oldest time.Time) {
	talk, err := transcript.Open(tool, path)
	if err != nil || talk.Read(0) != nil {
		return
	}
	all := slices.DeleteFunc(talk.Exchanges(), func(x transcript.Exchange) bool { return x.At().Before(oldest.Add(-sameTextBefore)) })
	if len(all) > 0 {
		f.talks = append(f.talks, talkFile{id: talkID{tool: tool, session: talk.Session(), path: talk.Path()}, all: all})
	}
}

// pairUp goes from what is sure to what is likely. Equal prompts in two conversations at the
// same time are told apart by the pane that a conversation already has.
func (f *filler) pairUp() {
	fits := f.fits()
	for _, known := range []bool{false, true} {
		for at, fit := range fits {
			if _, used := f.pairs[fit.place]; used || f.taken[fit.turn] {
				continue
			}
			pane := f.turns[fit.turn].StringProp("paneId")
			mine := f.owner[fit.place.talk][pane]
			switch {
			case fit.rank == 0 || mine:
			case known && len(f.owner[fit.place.talk]) > 0, fit.rank >= onlyTime:
				continue // another pane has it, or only the time fits
			case f.rival(fits, at):
				f.vague[fit.turn] = true
				continue
			}
			f.pair(fit, pane)
		}
	}
}

func (f *filler) pair(fit fillFit, pane string) {
	f.pairs[fit.place], f.taken[fit.turn] = fit.turn, true
	delete(f.vague, fit.turn)
	if f.owner[fit.place.talk] == nil {
		f.owner[fit.place.talk] = map[string]bool{}
	}
	f.owner[fit.place.talk][pane] = true
}

// rival reports whether the turn fits an exchange of another conversation just as well.
func (f *filler) rival(fits []fillFit, at int) bool {
	fit := fits[at]
	for _, other := range fits[at+1:] {
		if other.rank > fit.rank {
			return false
		}
		if _, used := f.pairs[other.place]; other.turn == fit.turn && other.place.talk != fit.place.talk && !used &&
			other.apart-fit.apart < 1500*time.Millisecond {
			return true
		}
	}
	return false
}

func (f *filler) fits() []fillFit {
	var out []fillFit
	for i, tr := range f.turns {
		tool := hookTool(tr.StringProp("harness"))
		for t, talk := range f.talks {
			if tool != talk.id.tool {
				continue
			}
			for j, x := range talk.all {
				rank, apart, ok := fitOf(tr, x, talk.id.session)
				if rank >= 1 && !nearEnough(tr, x, apart) {
					ok, rank = ok && apart < atOnce, onlyTime
				}
				if ok {
					out = append(out, fillFit{turn: i, place: talkPlace{t, j}, rank: rank, apart: apart})
				}
			}
		}
	}
	slices.SortStableFunc(out, func(a, b fillFit) int {
		return cmp.Or(cmp.Compare(a.rank, b.rank), cmp.Compare(a.apart, b.apart))
	})
	return out
}

// nearEnough is strict with short prompts, which people say again and again.
func nearEnough(tr domain.Record, x transcript.Exchange, apart time.Duration) bool {
	if len(x.Prompt()) >= 12 {
		return true
	}
	return apart < 20*time.Second && sameWords(tr.StringProp("prompt"), x.Prompt())
}

// paneFor is the pane where an exchange without a turn took place: that of the last turn
// before it in the same conversation. One before the first known turn is left out, because
// nobody knows where the conversation was then.
func (f *filler) paneFor(talk, exchange int) (domain.Record, bool) {
	x := f.talks[talk].all[exchange]
	for j := exchange - 1; j >= 0; j-- {
		turn, ok := f.pairs[talkPlace{talk, j}]
		if !ok {
			continue
		}
		pane, ok := f.panes[f.turns[turn].StringProp("paneId")]
		over := pane.StringProp("runStatus") == "exited" && x.At().After(pane.UpdatedAt.Add(time.Minute))
		return pane, ok && !over
	}
	return domain.Record{}, false
}

// isCopy reports an exchange that is in another conversation too, because a tool resumed it
// under a new name. Only the first file with it, or the one with the turn, counts.
func (f *filler) isCopy(talk, exchange int) bool {
	x := f.talks[talk].all[exchange]
	for i, other := range f.talks {
		if i == talk || other.id.tool != f.talks[talk].id.tool {
			continue
		}
		for j, y := range other.all {
			_, hasTurn := f.pairs[talkPlace{i, j}]
			if y.At().Equal(x.At()) && y.Prompt() == x.Prompt() && (hasTurn || i < talk) {
				return true
			}
		}
	}
	return false
}

func (f *filler) countLeft(rep *FillReport) {
	for i, tr := range f.turns {
		switch {
		case !transcript.Saves(tr.StringProp("harness")):
			rep.Shell++
		case f.vague[i]:
			rep.Unclear++
		case !f.taken[i]:
			rep.NotFound++
		}
	}
}

// improve writes the texts of one turn. Its place in lists stays as it is.
func (f *filler) improve(ctx context.Context, out *Extractor, rep *FillReport, tr domain.Record, x transcript.Exchange, talk talkID, with string, write bool) {
	rep.Found++
	rep.ByTool[talk.tool]++
	patch := textPatch(tr, x, talk, with, out.now())
	if len(patch) == 0 || settled(tr, x) {
		return
	}
	_, prompt := patch["prompt"]
	answer, answered := patch["response"].(string)
	if prompt {
		rep.Prompts++
	}
	if answered {
		rep.Answers++
		if len(answer) > len(tr.StringProp("response")) {
			rep.Longer++
		}
	}
	if prompt || answered {
		rep.Improved++
	}
	if !write {
		return
	}
	patch = maps.Clone(patch)
	patch["updatedAt"] = tr.UpdatedAt.UTC().Format(time.RFC3339Nano)
	if _, err := out.patchTurn(store.Automatic(ctx), tr, patch); err != nil {
		rep.Failed++
	}
}
