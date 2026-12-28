// Package callerpane carries the pane that an agent's action comes from, so that what the action
// makes belongs to that pane.
package callerpane

import (
	"context"
	"strings"
	"sync"

	"bright/internal/domain"
)

type scopeKey struct{}

// Scope is one action that comes from a pane, with the records it has made. A nil Scope is an
// action that comes from no pane.
type Scope struct {
	pane      string
	mu        sync.Mutex
	artifacts []domain.Record
	created   []domain.Record
	closed    bool
}

// In marks what is made with the returned context as made from the pane. Without a pane the
// context stays as it is.
func In(ctx context.Context, paneID string) (context.Context, *Scope) {
	if paneID = strings.TrimSpace(paneID); paneID == "" {
		return ctx, nil
	}
	s := &Scope{pane: paneID}
	return context.WithValue(ctx, scopeKey{}, s), s
}

// Without takes the pane off, for work that goes on by itself and for Bright's own bookkeeping.
// Actions within it do not look for the pane again.
func Without(ctx context.Context) context.Context {
	return context.WithValue(ctx, scopeKey{}, (*Scope)(nil))
}

// Of is the pane of ctx. known is also true after Without, where the pane is empty.
func Of(ctx context.Context) (paneID string, known bool) {
	s, known := ctx.Value(scopeKey{}).(*Scope)
	return s.PaneID(), known
}

// Resolve picks the effective caller pane ID from explicit arg, context scope (respecting
// Without), owner-hand guard, or store-backed fallback.
func Resolve(ctx context.Context, explicit string, ownerHand bool, fallback func(context.Context) string) string {
	if explicit = strings.TrimSpace(explicit); explicit != "" {
		return explicit
	}
	if pid, known := Of(ctx); known {
		return pid
	}
	if ownerHand || fallback == nil {
		return ""
	}
	return strings.TrimSpace(fallback(ctx))
}

// Stamp gives the properties of a new record the pane of ctx, unless they name one or records of
// this kind do not belong to a pane.
func Stamp(ctx context.Context, schema domain.NounSchema, kind string, props map[string]any) {
	if pane, _ := Of(ctx); pane != "" && domain.AutoPaneRecord(kind, schema) && strings.TrimSpace(domain.FormatValue(props["paneId"])) == "" {
		props["paneId"] = pane
	}
}

func isBookkeepingKind(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "", "event", "setting", "binding", "mode", "noun", "theme", "filter_mode", "seed", "data_version", "step_signal":
		return true
	}
	return false
}

// Note keeps a newly created record for the action that made it: all non-bookkeeping records
// for project inheritance, and pane-eligible artifacts for caller-pane relation wiring.
func Note(ctx context.Context, schema domain.NounSchema, rec domain.Record) {
	s, _ := ctx.Value(scopeKey{}).(*Scope)
	if s == nil || isBookkeepingKind(rec.Kind) {
		return
	}
	cloned := rec.Clone()
	isArtifact := domain.AutoPaneRecord(rec.Kind, schema) && strings.TrimSpace(cloned.StringProp("paneId")) != ""
	s.record(cloned, isArtifact)
}

// NoteUpserted keeps an upserted record (such as page.create --slug) for the calling pane's action.
func NoteUpserted(ctx context.Context, schema domain.NounSchema, rec domain.Record) {
	s, _ := ctx.Value(scopeKey{}).(*Scope)
	if s == nil || isBookkeepingKind(rec.Kind) {
		return
	}
	cloned := rec.Clone()
	isArtifact := domain.AutoPaneRecord(rec.Kind, schema)
	if isArtifact && strings.TrimSpace(cloned.StringProp("paneId")) == "" {
		if cloned.Props == nil {
			cloned.Props = map[string]any{}
		}
		cloned.Props["paneId"] = s.PaneID()
	}
	s.record(cloned, isArtifact)
}

// PaneID returns the pane ID of the scope, or empty for a nil scope.
func (s *Scope) PaneID() string {
	if s == nil {
		return ""
	}
	return s.pane
}

// Close ends the action and returns the pane-eligible artifact records it made.
func (s *Scope) Close() []domain.Record {
	artifacts, _ := s.CloseAll()
	return artifacts
}

// CloseAll ends the action and returns both pane-eligible artifacts and all created/upserted
// non-bookkeeping records. What a goroutine makes later is not kept.
func (s *Scope) CloseAll() (artifacts, created []domain.Record) {
	if s == nil {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	artifacts, created = s.artifacts, s.created
	s.artifacts, s.created, s.closed = nil, nil, true
	return artifacts, created
}

func (s *Scope) record(rec domain.Record, isArtifact bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.created = append(s.created, rec)
	if isArtifact {
		s.artifacts = append(s.artifacts, rec)
	}
}
