package store

import (
	"context"
	"database/sql"
	"errors"

	"ofam.dev/mabuchii/internal/domain"
)

// writerLocked is what a write reads from: the transaction that it shares with others, or the
// connection that writes. There is only one, so a write must not read beside its transaction.
func (s *Store) writerLocked() (querier, error) {
	if s.shared != nil {
		return s.shared, nil
	}
	return s.openDBLocked()
}

// writeStep is one change that is saved as a whole or not at all: a transaction, or a savepoint in
// the transaction that several changes share. Then one that fails takes no other with it.
type writeStep struct {
	store  *Store
	tx     *sql.Tx
	part   bool // of a shared transaction
	before stagedMark
}

func (w writeStep) within() *sql.Tx { return w.tx }

func (s *Store) beginStepLocked(ctx context.Context) (writeStep, error) {
	if s.shared != nil {
		_, err := s.shared.ExecContext(ctx, `SAVEPOINT one_change`)
		return writeStep{store: s, tx: s.shared, part: true, before: s.outside.mark(s.shared)}, err
	}
	db, err := s.openDBLocked()
	if err != nil {
		return writeStep{}, err
	}
	tx, err := db.BeginTx(ctx, nil)
	return writeStep{store: s, tx: tx}, err
}

// unstage forgets the history of a change that was taken back.
func (s *Store) unstage(tx *sql.Tx, before stagedMark) { s.outside.backTo(tx, before) }

func (w writeStep) keep(ctx context.Context) error {
	if !w.part {
		return w.store.commitLocked(w.tx)
	}
	_, err := w.tx.ExecContext(ctx, `RELEASE one_change`)
	return err
}

func (w writeStep) takeBack(ctx context.Context) {
	if !w.part {
		_ = w.tx.Rollback()
		return
	}
	// Without the caller's ctx: a change that was given up must not stay in what the others save.
	_, _ = w.tx.ExecContext(context.WithoutCancel(ctx), `ROLLBACK TO one_change; RELEASE one_change`)
	w.store.unstage(w.tx, w.before)
}

// plainChange is a change of properties, ready to be saved together with others.
type plainChange struct {
	ctx    context.Context
	ref    domain.Ref
	tagged *taggedWrite
}

func (c plainChange) context() context.Context { return c.ctx }
func (c plainChange) on() domain.Ref           { return c.ref }
func (c plainChange) tags() *taggedWrite       { return c.tagged }

// changed is what became of one of them.
type changed struct {
	rec  domain.Record
	news []domain.Event
	err  error
}

func (c changed) record() domain.Record  { return c.rec }
func (c changed) events() []domain.Event { return c.news }
func (c changed) failure() error         { return c.err }

func (s *Store) preparePatch(ctx context.Context, ref domain.Ref, patch map[string]any) (plainChange, error) {
	if err := refuseSideNouns(ref.Kind); err != nil {
		return plainChange{}, err
	}
	tagged := s.readTagsOfPatch(ctx, ref, patch)
	return plainChange{ctx: ctx, ref: ref, tagged: tagged}, s.guardChange(ctx, ref, tagged.write())
}

// patchTogether saves several changes in one transaction. Each is one of its own in the history
// and for undo, and one that is refused leaves the others alone. No record may be there twice. The
// answers are in the order of the changes.
func (s *Store) patchTogether(ctx context.Context, changes []plainChange) []error {
	did := s.patchAll(ctx, changes)
	errs := make([]error, len(changes))
	for i, one := range did {
		if errs[i] = one.failure(); errs[i] != nil {
			continue
		}
		for _, ev := range one.events() {
			s.notify(ev)
		}
		ref := one.record().Ref()
		askedFor(changes[i].context(), ref, changes[i].tags().write()).done(ref)
		s.makeByTags(changes[i].context(), changes[i].tags(), one.record())
	}
	return errs
}

func (s *Store) patchAll(ctx context.Context, changes []plainChange) []changed {
	did := make([]changed, len(changes))
	none := func(err error) []changed {
		for i := range did {
			if did[i].failure() == nil {
				did[i] = changed{err: err}
			}
		}
		return did
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	db, err := s.openDBLocked()
	if err != nil {
		return none(err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return none(err)
	}
	// The first statement writes, though it finds no row. So nobody else can write between what a
	// change reads and what it saves.
	if _, err := tx.ExecContext(ctx, `UPDATE undo_state SET id = id WHERE id < 0`); err != nil {
		_ = tx.Rollback()
		return none(err)
	}
	s.shared = tx
	defer func() { s.shared = nil }()
	for i, c := range changes {
		rec, news, err := s.patchLocked(c.context(), c.on(), c.tags().write(), c.tags().names(), nil)
		did[i] = changed{rec: rec, news: news, err: err}
	}
	if err := s.commitLocked(tx); err != nil {
		return none(errors.Join(err, tx.Rollback()))
	}
	return did
}
