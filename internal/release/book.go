// Package release keeps a record of each version of a repo, and of each branch in each try to make
// it. The steps that make a release write here by the way, so no pipeline and no agent has to know of
// it. What goes wrong here is told to the owner, and never stops a release.
package release

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
)

const (
	kindRelease = "release"
	kindPart    = "release_part"

	// writeLimit is the longest that a step of a release waits for its record.
	writeLimit = 10 * time.Second
)

// Book writes the records of releases.
type Book struct {
	store     *store.Store
	turn      chan struct{} // whoever writes has it, so that a release is not opened twice
	wake      chan struct{}
	mu        sync.Mutex // guards the fields below
	quit      context.CancelFunc
	ended     chan struct{}
	closePane func(paneID string) error
}

// NewBook makes one for a store. It does nothing by itself before Start.
func NewBook(st *store.Store) *Book {
	return &Book{store: st, turn: make(chan struct{}, 1), wake: make(chan struct{}, 1)}
}

// SetPaneCloser registers a callback to stop a live PTY before archiving a finished pane.
func (b *Book) SetPaneCloser(fn func(paneID string) error) {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.closePane = fn
	b.mu.Unlock()
}

func (b *Book) paneCloser() func(paneID string) error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	fn := b.closePane
	b.mu.Unlock()
	return fn
}

// on is false when the owner turned the records off, and for data that knows no releases.
func (b *Book) on(ctx context.Context) bool {
	if b == nil || b.store == nil || !b.store.SettingOn(ctx, domain.RecordReleasesSetting) {
		return false
	}
	_, err := b.store.Get(ctx, domain.Ref{Kind: "noun", ID: kindRelease})
	return !errors.Is(err, store.ErrNotFound)
}

// done is what was noted when something was taken over, and marked notes it. What the owner deleted
// after that does not come back by itself.
func (b *Book) done(ctx context.Context, id string) (mark domain.Record, ever bool, err error) {
	mark, err = b.store.Get(ctx, domain.Ref{Kind: "seed", ID: id})
	if errors.Is(err, store.ErrNotFound) {
		return mark, false, nil
	}
	return mark, err == nil, err
}

func (b *Book) marked(ctx context.Context, id, title, upTo string) error {
	mark, err := b.make(ctx, "seed", id, map[string]any{"title": title, "version": upTo, "appliedAt": stamp(time.Now())}, time.Time{})
	if err != nil || mark.StringProp("version") == upTo {
		return err
	}
	_, err = b.patch(ctx, mark, map[string]any{"version": upTo, "appliedAt": stamp(time.Now())})
	return err
}

// holding does something while nobody else writes here.
func (b *Book) holding(ctx context.Context, do func(context.Context) error) (err error) {
	select {
	case b.turn <- struct{}{}:
	case <-ctx.Done():
		return fmt.Errorf("the records are being written by somebody else: %w", ctx.Err())
	}
	defer func() { <-b.turn }()
	return unbroken(ctx, do)
}

// unbroken makes an error of what breaks, because a release must not break by its record.
func unbroken(ctx context.Context, do func(context.Context) error) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("it broke: %v", p)
		}
	}()
	return do(ctx)
}

// note writes for a step of a run. An error is told and does not come back: the step did its work, and
// that counts.
func (b *Book) note(ctx context.Context, runID, what string, do func(context.Context) error) {
	ctx, cancel := context.WithTimeout(store.Automatic(context.WithoutCancel(ctx)), writeLimit)
	defer cancel()
	if !b.on(ctx) {
		return
	}
	if err := b.holding(ctx, do); err != nil {
		b.tell(ctx, runID, what, err)
	}
}

// tell puts an error where the owner reads it, once for each run and thing.
func (b *Book) tell(ctx context.Context, runID, what string, problem error) {
	fmt.Fprintf(os.Stderr, "mabuchii: the record of the release: %s: %v\n", what, problem)
	ctx, cancel := context.WithTimeout(store.Automatic(context.WithoutCancel(ctx)), writeLimit)
	defer cancel()
	props := map[string]any{
		"title": "The record of a release is not complete", "role": "system", "status": "done", "source": "daemon", "initiatedBy": domain.TurnInitiatedBySystem, "unread": true,
		"response": fmt.Sprintf("The release itself goes on.\n\nMabuchii could not write down %s:\n\n%v\n\nIt tries again when its daemon starts, and with the action \"Take over old releases\".", what, problem),
	}
	id := idOf("turn", runID, what)
	if _, err := b.store.Get(ctx, domain.Ref{Kind: "turn", ID: id}); err == nil {
		return // said already
	}
	if _, err := b.store.Create(ctx, "turn", id, props); err != nil {
		fmt.Fprintf(os.Stderr, "mabuchii: put that in the feed: %v\n", err)
	}
}

// idOf gives the same thing the same ID each time, so that it is never made twice.
func idOf(kind string, about ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(about, "\x00")))
	return kind + "-" + hex.EncodeToString(sum[:5])
}

func (b *Book) release(ctx context.Context, id string) (domain.Record, error) {
	return b.store.Get(ctx, domain.Ref{Kind: kindRelease, ID: id})
}

func (b *Book) patch(ctx context.Context, rec domain.Record, props map[string]any) (domain.Record, error) {
	if len(props) == 0 {
		return rec, nil
	}
	return b.store.Patch(ctx, rec.Ref(), props)
}

// link says on a record in which release it was. An old record keeps its place in every list: its date
// moves by the least there is, which is enough to be noticed.
func (b *Book) link(ctx context.Context, ref domain.Ref, releaseID string) error {
	for range 5 {
		rec, err := b.store.Get(ctx, ref)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil || rec.StringProp("releaseId") == releaseID {
			return err
		}
		_, err = b.store.PatchIf(ctx, ref, map[string]any{"releaseId": releaseID, "updatedAt": rec.UpdatedAt.Add(1)}, func(now domain.Record) error {
			if !now.UpdatedAt.Equal(rec.UpdatedAt) {
				return errMoved
			}
			return nil
		})
		if !errors.Is(err, errMoved) {
			return err
		}
	}
	return errMoved
}

var errMoved = errors.New("the record keeps changing")

// chain are the IDs of a run and of those that it goes on from after a restart, the newest first. All of
// them are one try. first is the one that it began with.
func (b *Book) chain(ctx context.Context, runID string) (runs []domain.Record, first string, err error) {
	if runID == "" {
		return nil, "", nil
	}
	if runs, err = b.store.RunAndBefore(ctx, runID); err != nil || len(runs) == 0 {
		return nil, "", err
	}
	return runs, runs[len(runs)-1].ID, nil
}

func isIn(runs []domain.Record, id string) bool {
	return id != "" && slices.ContainsFunc(runs, func(r domain.Record) bool { return r.ID == id })
}

// ofChain is the release that a try belongs to.
func (b *Book) ofChain(ctx context.Context, runs []domain.Record) (domain.Record, bool, error) {
	if len(runs) == 0 {
		return domain.Record{}, false, nil
	}
	for _, run := range runs {
		if id := run.StringProp("releaseId"); id != "" {
			rel, err := b.release(ctx, id)
			if !errors.Is(err, store.ErrNotFound) {
				return rel, err == nil, err
			}
		}
	}
	all, err := b.store.List(ctx, domain.Query{Kind: kindRelease, IncludeArchived: true})
	i := slices.IndexFunc(all, func(rel domain.Record) bool { return isIn(runs, rel.StringProp("runId")) })
	if err != nil || i < 0 {
		return domain.Record{}, false, err
	}
	return all[i], true, nil
}

// partsOf are the parts of a release in one try, or in all of them when try is 0.
func (b *Book) partsOf(ctx context.Context, rel domain.Record, try int) ([]domain.Record, error) {
	parts, err := b.store.List(ctx, domain.Query{Kind: kindPart, IncludeArchived: true, Filters: map[string]string{"releaseId": rel.ID}})
	return slices.DeleteFunc(parts, func(p domain.Record) bool { return try > 0 && p.IntProp("try") != try }), err
}

// makesReleases recognizes both catalog actions and a queue that ships a prepared tag.
func makesReleases(steps []pipeline.StepSpec) bool {
	_, ship := shellRelease(steps)
	return ship != "" || slices.ContainsFunc(steps, func(s pipeline.StepSpec) bool {
		return s.Action == "branch.next_tag" || s.Action == "branch.push" && domain.FormatValue(s.Args["tag"]) != ""
	})
}

// firstLine is the short reason: one line, and not the data that a program wrote.
func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	if i := strings.IndexAny(line, "[{"); i >= 0 {
		line = line[:i]
	}
	line = strings.TrimRight(strings.TrimSpace(line), ":")
	if r := []rune(line); len(r) > 200 {
		return string(r[:199]) + "…"
	}
	return line
}

func stamp(at time.Time) string { return at.UTC().Format(time.RFC3339) }
