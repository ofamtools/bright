// Package watch reads sources outside Bright, such as GitHub, by itself and keeps the records
// of what it finds true. It only reads. Every read is written down where a page can show it, and
// a record is written only when something in it changed.
package watch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"bright/internal/domain"
	"bright/internal/store"
)

// Source is one place to read. Another source, such as a chat or a tracker, is another Source:
// the Watcher does the timing, the limits, the writing and the list of reads for all of them.
type Source interface {
	// Name is the word that the list of reads files the source under.
	Name() string
	// Accounts are the logins it can read as. It asks nothing of the network.
	Accounts(ctx context.Context) ([]string, error)
	// Read reads everything of one account. open are the keys of the items that were open at
	// the last read, so that it can say what became of those that are gone.
	Read(ctx context.Context, account string, open []string) (Result, error)
}

// Detailer is a Source that can also read one thing in full when a page asks for it.
type Detailer interface {
	// Detail reads the thing with this key as one account, and gives it as JSON.
	Detail(ctx context.Context, account, key string) ([]byte, Result, error)
}

// Refusal is the error of a Source that the login is not taken any more. Asking again does not
// help until the owner logs in, so the Watcher leaves such a login alone for a while.
type Refusal string

func (r Refusal) Error() string { return string(r) }

// Result is what one read found, and what it cost.
type Result struct {
	Items           []Item
	Used, Left, Max int
}

// Item is one thing of a source: the noun of its record, the property and value that find the
// record again, and the properties as they are now.
type Item struct {
	Kind, KeyProp, Key string
	Props              map[string]any
	Gone               bool // it is over (merged, closed): Props say how, and nothing is made for it
}

// Options are the settings of a Watcher, read again before each read.
type Options struct {
	On       bool
	Every    time.Duration // 0: only when asked
	Accounts []string      // empty: all
	Keep     func(Item) bool
}

const (
	askEvery   = 2 * time.Second // how often it looks whether somebody asked for a read
	readLimit  = time.Minute
	lowOnCalls = 10 // below a tenth of the calls it reads half as often
	origin     = "Pull request reader"
	refusedFor = time.Hour // a login that was refused is asked again after this, or by hand
)

// Watcher reads one Source for as long as it runs.
type Watcher struct {
	store   *store.Store
	source  Source
	options func(context.Context) Options
	now     func() time.Time

	mu      sync.Mutex
	last    time.Time
	slow    bool
	refused map[string]time.Time // by login: when it was refused
	cancel  context.CancelFunc
	ended   chan struct{}
}

func New(st *store.Store, source Source, options func(context.Context) Options) *Watcher {
	return &Watcher{store: st, source: source, options: options, now: time.Now}
}

// Start runs the Watcher in the background until Stop.
func (w *Watcher) Start() {
	ctx, cancel := context.WithCancel(context.Background())
	w.mu.Lock()
	w.cancel, w.ended = cancel, make(chan struct{})
	ended := w.ended
	w.mu.Unlock()
	go func() {
		defer close(ended)
		tick := time.NewTicker(askEvery)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if err := w.Step(ctx); err != nil && ctx.Err() == nil && !errors.Is(err, store.ErrClosed) {
					fmt.Fprintf(os.Stderr, "bright daemon: reading %s: %v\n", w.source.Name(), err)
				}
			}
		}
	}()
}

// Stop waits for a read that is under way, because the store is closed next.
func (w *Watcher) Stop() {
	w.mu.Lock()
	cancel, ended := w.cancel, w.ended
	w.cancel, w.ended = nil, nil
	w.mu.Unlock()
	if cancel != nil {
		cancel()
		<-ended
	}
}

// Step reads when it is time, or when somebody asked. Otherwise it does nothing.
func (w *Watcher) Step(ctx context.Context) error {
	opts := w.options(ctx)
	if !opts.On {
		return nil
	}
	if d, ok := w.source.(Detailer); ok {
		if err := w.details(ctx, d); err != nil {
			return err
		}
	}
	asked, byHand, err := w.store.TakeSourceAsk(ctx, w.source.Name())
	if err != nil {
		return err
	}
	w.mu.Lock()
	every, last := opts.Every, w.last
	if w.slow {
		every *= 2
	}
	w.mu.Unlock()
	if !asked && (every <= 0 || w.now().Sub(last) < every) {
		return nil
	}
	return w.ReadAll(ctx, opts, byHand)
}

// details reads the single things that a page asked for, each as the account that its record
// names, and stores them beside the last good copy.
func (w *Watcher) details(ctx context.Context, d Detailer) error {
	name := w.source.Name()
	keys, err := w.store.SourceDetailAsks(ctx, name)
	if err != nil || len(keys) == 0 {
		return err
	}
	recs, _ := w.store.List(ctx, domain.Query{Kind: "pr", IncludeArchived: true})
	for _, key := range keys {
		account := ""
		of, _, _ := strings.Cut(key, "#") // a part of the thing, such as one commit, is read as the thing is
		for _, rec := range recs {
			if rec.StringProp("url") == of {
				account = rec.StringProp("account")
			}
		}
		read := domain.SourceRead{Source: name, Account: account, At: w.now(), Items: 1, Note: domain.PullOneNote}
		got := domain.SourceDetail{Key: key, At: read.At}
		if account == "" {
			got.Error = "no login is known for this pull request"
		} else {
			callCtx, cancel := context.WithTimeout(ctx, readLimit)
			body, res, err := d.Detail(callCtx, account, key)
			cancel()
			read.Took, read.Used, read.Left, read.Max = w.now().Sub(read.At), res.Used, res.Left, res.Max
			if got.Body = body; err != nil {
				got.Error = err.Error()
			}
		}
		read.Error = got.Error
		if err := w.store.PutSourceDetail(ctx, name, got); err != nil {
			return err
		}
		if err := w.store.AddSourceRead(ctx, read); err != nil {
			return err
		}
	}
	return nil
}

// leftAlone reports whether a login was refused not long ago.
func (w *Watcher) leftAlone(account string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	at, ok := w.refused[account]
	return ok && w.now().Sub(at) < refusedFor
}

func (w *Watcher) noteRefusal(account string, refused bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.refused == nil {
		w.refused = map[string]time.Time{}
	}
	if delete(w.refused, account); refused {
		w.refused[account] = w.now()
	}
}

// ReadAll reads every account once and writes down how it went. A login that was refused is
// read again only after an hour, or when the owner asked by hand.
func (w *Watcher) ReadAll(ctx context.Context, opts Options, byHand bool) error {
	w.mu.Lock()
	w.last = w.now()
	w.mu.Unlock()
	name := w.source.Name()
	accounts, err := w.source.Accounts(ctx)
	if err == nil && len(accounts) == 0 {
		err = errors.New("no login to read as")
	}
	if err != nil {
		return w.store.AddSourceRead(ctx, domain.SourceRead{Source: name, At: w.now(), Error: err.Error()})
	}
	slow := false
	for _, account := range accounts {
		if len(opts.Accounts) > 0 && !containsFold(opts.Accounts, account) {
			continue
		}
		if !byHand && w.leftAlone(account) {
			continue
		}
		read := domain.SourceRead{Source: name, Account: account, At: w.now()}
		callCtx, cancel := context.WithTimeout(ctx, readLimit)
		res, err := w.source.Read(callCtx, account, w.openKeys(ctx, account))
		cancel()
		read.Took, read.Used, read.Left, read.Max = w.now().Sub(read.At), res.Used, res.Left, res.Max
		var refusal Refusal
		w.noteRefusal(account, errors.As(err, &refusal))
		if err != nil {
			read.Error = err.Error()
			if refusal != "" {
				read.Note = "asked again in an hour, or with R"
			}
		} else {
			read.Items, read.Changed, err = w.apply(ctx, account, res.Items, opts.Keep)
			if err != nil {
				read.Error = "could not write what was read: " + err.Error()
			}
		}
		if read.Max > 0 && read.Left*lowOnCalls < read.Max {
			slow = true
			read.Note = "few calls left: reading half as often"
		}
		if err := w.store.AddSourceRead(ctx, read); err != nil {
			return err
		}
	}
	w.mu.Lock()
	w.slow = slow
	w.mu.Unlock()
	return nil
}

func containsFold(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(strings.TrimSpace(x), s) {
			return true
		}
	}
	return false
}

// openKeys are the pull requests of an account that the records call open.
func (w *Watcher) openKeys(ctx context.Context, account string) []string {
	recs, _ := w.store.List(ctx, domain.Query{Kind: "pr", IncludeArchived: true})
	var out []string
	for _, rec := range recs {
		st := rec.StringProp("status")
		listed := rec.BoolProp("mine") || rec.StringProp("reviewAsked") != "" || rec.StringProp("myReviewAt") != ""
		if listed && rec.StringProp("account") == account && st != "merged" && st != "closed" && rec.StringProp("url") != "" {
			out = append(out, rec.StringProp("url"))
		}
	}
	return out
}

// apply writes what differs, and only that. It returns how many items there are and how many
// records changed.
func (w *Watcher) apply(ctx context.Context, account string, items []Item, keep func(Item) bool) (n, changed int, err error) {
	ctx = domain.WithOrigin(ctx, origin)
	byKey := map[string]domain.Record{}
	for _, it := range items {
		if _, done := byKey[it.Kind]; !done {
			byKey[it.Kind] = domain.Record{}
			recs, lerr := w.store.List(ctx, domain.Query{Kind: it.Kind, IncludeArchived: true})
			if lerr != nil {
				return 0, 0, lerr
			}
			for _, rec := range recs {
				if key := rec.StringProp(it.KeyProp); key != "" {
					byKey[it.Kind+"\x00"+key] = rec
				}
			}
		}
	}
	for _, it := range items {
		if keep != nil && !it.Gone && !keep(it) {
			continue
		}
		rec, known := byKey[it.Kind+"\x00"+it.Key]
		if !it.Gone {
			n++
		}
		if !known {
			if it.Gone {
				continue
			}
			props := map[string]any{it.KeyProp: it.Key, "account": account}
			for k, v := range it.Props {
				props[k] = v
			}
			if _, err := w.store.Create(ctx, it.Kind, "", props); err != nil {
				return n, changed, err
			}
			changed++
			continue
		}
		patch := map[string]any{}
		for k, v := range it.Props {
			if text(v) != rec.StringProp(k) {
				patch[k] = v
			}
		}
		if has := rec.StringProp("account"); !it.Gone && has != account && (has == "" || mineOf(it)) {
			patch["account"] = account // the login that it is yours as wins over one that only reviews
		}
		if len(patch) == 0 {
			continue
		}
		if _, err := w.store.Patch(ctx, rec.Ref(), patch); err != nil {
			return n, changed, err
		}
		changed++
	}
	return n, changed, nil
}

func mineOf(it Item) bool { b, _ := it.Props["mine"].(bool); return b }

func text(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case bool:
		return strconv.FormatBool(t)
	case int:
		return strconv.Itoa(t)
	}
	return domain.FormatValue(v)
}
