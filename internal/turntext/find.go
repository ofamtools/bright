package turntext

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-agentkit/transcript"
)

const (
	// The clock of the screen and that of the tool differ by the start of the tool and by
	// the time that a prompt waits in its queue.
	sameTextBefore = 2 * time.Minute
	sameTextAfter  = 2 * time.Hour
	alikeWithin    = 10 * time.Minute
	shortWithin    = 20 * time.Second // "yes" is said in many places
	shortText      = 12
	tooClose       = 1500 * time.Millisecond
)

var (
	errNone    = errors.New("No saved conversation has this turn.")
	errUnclear = errors.New("Two saved conversations fit this turn equally well.")

	// ErrGone is about a file that cannot be read.
	ErrGone = errors.New("The agent's conversation file is gone.")

	// ErrWaits and ErrTakenBack are about a message that the agent has not begun with. It has no
	// answer, whatever the agent writes meanwhile.
	ErrWaits     = errors.New("The agent has not begun with this message.")
	ErrTakenBack = errors.New("This message left the waiting line, and the agent did not begin with it.")
)

// Found is the exchange of a turn, and where it is.
type Found struct {
	exchange transcript.Exchange
	talk     *transcript.Reader
}

func (f *Found) Exchange() transcript.Exchange { return f.exchange }
func (f *Found) none() bool                    { return f.talk == nil }

// Changed is when the agent wrote to the conversation the last time. It is zero when nothing was
// found.
func (f *Found) Changed() time.Time {
	if f.talk == nil {
		return time.Time{}
	}
	return f.talk.Changed()
}

// Began is the place of a run of the agent in the order of the conversation; 0 is unknown.
func (f *Found) Began(run string) int { return f.talk.Began(run) }

// Last reports whether the person has asked nothing after this in the conversation. What the
// agent says later belongs to the last exchange.
func (f *Found) Last() bool {
	for _, x := range slices.Backward(f.talk.Exchanges()) {
		if !x.Local() {
			return x.ID() == f.exchange.ID()
		}
	}
	return false
}

// Pointer is what a turn keeps to find its text again: the file, the session and the prompt.
func (f *Found) Pointer() map[string]any {
	return map[string]any{"transcriptPath": f.talk.Path(), "sessionId": f.talk.Session(), "promptId": f.exchange.ID()}
}

// Finder looks for turns in saved conversations. It reads each file once.
type Finder struct {
	ctx    context.Context
	store  *store.Store
	home   string
	tail   int64
	atRest bool
	talks  map[string]*transcript.Reader // nil for a file that cannot be read
	owners map[string]string             // the pane of each conversation; nil: the turns were not read yet
	stops  map[string][]time.Time        // when the agent stopped, in each conversation
}

// NewFinder reads at most the last tail bytes of a file; 0 is all.
func NewFinder(ctx context.Context, st *store.Store, tail int64) *Finder {
	return &Finder{ctx: ctx, store: st, home: homeOf(st.Path()), tail: tail, talks: map[string]*transcript.Reader{}}
}

// AtRest says that the agents stopped, so that their last text counts as the answer.
func (f *Finder) AtRest() { f.atRest = true }

// blind reports a database that is nobody's work, such as one of a trial.
func (f *Finder) blind() bool { return f.home == "" }

// Find goes to the place that the turn names. A turn that names none is found by its prompt
// and its time, in the conversations that no other pane has.
func (f *Finder) Find(turn domain.Record) (Found, error) {
	tool := turn.StringProp("harness")
	if path := turn.StringProp("transcriptPath"); path != "" {
		talk := f.talk(tool, path)
		if talk == nil {
			return Found{}, ErrGone
		}
		return f.within(turn, talk)
	}
	if f.store != nil {
		if pid := strings.TrimSpace(turn.StringProp("paneId")); pid != "" {
			if pane, err := f.store.Get(f.ctx, domain.Ref{Kind: "pane", ID: pid}); err == nil {
				if path := strings.TrimSpace(pane.StringProp("transcriptPath")); path != "" {
					if talk := f.talk(tool, path); talk != nil {
						if found, err := f.within(turn, talk); err == nil {
							return found, nil
						}
					}
				}
			}
		}
	}
	var talks []*transcript.Reader
	for _, path := range transcript.Find(f.home, tool, turn.CreatedAt.Add(-time.Minute)) {
		session, mine := transcript.SessionOf(tool, path), turn.StringProp("sessionId")
		if owner := f.owner(session); mine != "" && mine != session || owner != "" && owner != turn.StringProp("paneId") {
			continue
		}
		if talk := f.talk(tool, path); talk != nil {
			talks = append(talks, talk)
		}
	}
	return f.nearest(turn, talks)
}

// within finds a turn in its conversation. The prompt ID leads there, but the ID from a hook is
// that of the work during which the message was sent. The message may have waited in line until
// that was over, so there its words must be the same too.
func (f *Finder) within(turn domain.Record, talk *transcript.Reader) (Found, error) {
	var named Found
	if id := turn.StringProp("promptId"); id != "" {
		for _, x := range talk.Exchanges() {
			if x.ID() == id {
				named = Found{x, talk}
			}
		}
	}
	isNamed := !named.none()
	if isNamed && turn.StringProp("promptSource") != domain.FromHook {
		return named, nil
	}
	best, err := f.nearest(turn, []*transcript.Reader{talk})
	if !isNamed || errors.Is(err, ErrWaits) || errors.Is(err, ErrTakenBack) {
		return best, err
	}
	message := soughtFor(turn)
	away := message.apart(named.Exchange())
	switch alike := message.alike(named.Exchange()) > 0.6; {
	case alike && (err != nil || away < message.apart(best.Exchange())+tooClose), !alike && err != nil && away < tooClose:
		return named, nil
	}
	return best, err
}

// nearest takes the exchange with the same prompt, or else a like one, that is closest in
// time. Two files that fit equally well are no answer: a wrong text is worse than none. A message
// that still waits in line is in no exchange.
func (f *Finder) nearest(turn domain.Record, talks []*transcript.Reader) (Found, error) {
	message := soughtFor(turn)
	best, err := closest(message.same, message, talks)
	if errors.Is(err, errNone) { // comparing every letter takes long
		best, err = closest(message.like, message, talks)
	}
	return best, err
}

func closest(fits func(transcript.Exchange) bool, message sought, talks []*transcript.Reader) (Found, error) {
	best, bestApart, err := Found{}, time.Duration(0), errNone
	take := func(talk *transcript.Reader, x transcript.Exchange, is error) {
		if !fits(x) {
			return
		}
		switch apart := message.apart(x); {
		case best.talk != nil && best.talk != talk && (apart-bestApart).Abs() < tooClose:
			err = errUnclear
		case best.talk == nil || apart < bestApart:
			best, bestApart, err = Found{x, talk}, apart, is
		}
	}
	for _, talk := range talks {
		for _, x := range talk.Exchanges() {
			take(talk, x, nil)
		}
		for _, x := range talk.Waiting() {
			if x.Stopped() {
				take(talk, x, ErrTakenBack)
			} else {
				take(talk, x, ErrWaits)
			}
		}
	}
	if err != nil {
		return Found{}, err
	}
	return best, nil
}

// sought is a message as Mabuchii saw it: its words, and when it was sent.
type sought struct {
	words string
	at    time.Time
}

func soughtFor(turn domain.Record) sought {
	prompt, _ := domain.StripContinuedPrefix(turn.StringProp("prompt"))
	return sought{words: plainWords(transcript.Typed(prompt)), at: turn.CreatedAt}
}

func plainWords(s string) string { return strings.Join(strings.Fields(s), " ") }

func (m sought) apart(x transcript.Exchange) time.Duration { return x.Sent().Sub(m.at).Abs() }

func (m sought) alike(x transcript.Exchange) float64 {
	return alikeWords(m.words, plainWords(x.Prompt()))
}

// near reports whether an exchange can be this message by its time.
func (m sought) near(x transcript.Exchange) bool {
	late := x.Sent().Sub(m.at)
	return late >= -sameTextBefore && late <= sameTextAfter && (!short(x) || late.Abs() <= shortWithin)
}

func (m sought) same(x transcript.Exchange) bool {
	return m.near(x) && m.words == plainWords(x.Prompt())
}

func (m sought) like(x transcript.Exchange) bool {
	return m.near(x) && !short(x) && m.apart(x) < alikeWithin && m.alike(x) > 0.6
}

func short(x transcript.Exchange) bool { return len(strings.TrimSpace(x.Prompt())) < shortText }

func (f *Finder) talk(tool, path string) *transcript.Reader {
	if talk, ok := f.talks[path]; ok {
		return talk
	}
	talk, err := transcript.Open(tool, path)
	if err == nil {
		f.readTurns()
		talk.Stopped(f.stops[talk.Session()])
		err = talk.Read(f.tail)
	}
	if err != nil {
		talk = nil
	} else if f.atRest {
		talk.AtRest()
	}
	f.talks[path] = talk
	return talk
}

// owner is the pane that has turns of a conversation.
func (f *Finder) owner(session string) string {
	f.readTurns()
	return f.owners[session]
}

// readTurns takes from the turns what they say about their conversations, once.
func (f *Finder) readTurns() {
	if f.owners != nil {
		return
	}
	f.owners, f.stops = map[string]string{}, map[string][]time.Time{}
	turns, _ := f.store.List(f.ctx, domain.Query{Kind: "turn", IncludeArchived: true})
	slices.SortStableFunc(turns, func(a, b domain.Record) int { return a.CreatedAt.Compare(b.CreatedAt) })
	for _, tr := range turns {
		session := tr.StringProp("sessionId")
		if session == "" {
			continue
		}
		f.owners[session] = tr.StringProp("paneId")
		if at, err := time.Parse(time.RFC3339Nano, tr.StringProp(domain.StoppedAtProp)); err == nil {
			f.stops[session] = append(f.stops[session], at)
		}
	}
}

// Alike compares a prompt as Mabuchii saw it with the one that the tool took in: 1 is equal.
// The keyboard loses pasted lines and has keys that were no text, so a part counts too.
func Alike(seen, asked string) float64 {
	return alikeWords(plainWords(transcript.Typed(seen)), plainWords(asked))
}

func alikeWords(a, b string) float64 {
	if a == b {
		return 1
	}
	if len(a) >= shortText && len(b) >= shortText {
		core := strings.TrimLeft(a, " .,;:!?0123456789")
		if len(core) >= shortText && (strings.Contains(b, core) || strings.Contains(a, b)) {
			return 0.95
		}
	}
	return min(Likeness(a, b), 0.94)
}

// Likeness compares two texts by their pairs of letters: 1 is the same, 0 has none in common.
func Likeness(a, b string) float64 {
	pairs := func(s string) (map[[2]rune]int, int) {
		r := []rune(strings.ToLower(s))
		if len(r) > 2000 {
			r = r[:2000]
		}
		out := map[[2]rune]int{}
		for i := 1; i < len(r); i++ {
			out[[2]rune{r[i-1], r[i]}]++
		}
		return out, max(0, len(r)-1)
	}
	pa, na := pairs(a)
	pb, nb := pairs(b)
	if na+nb == 0 {
		return 0
	}
	common := 0
	for p, n := range pa {
		common += min(n, pb[p])
	}
	return 2 * float64(common) / float64(na+nb)
}
