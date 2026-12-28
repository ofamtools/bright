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
	pane   string
	mu     sync.Mutex
	made   []domain.Record
	closed bool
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
	return s.paneID(), known
}

// Stamp gives the properties of a new record the pane of ctx, unless they name one or records of
// this kind do not belong to a pane.
func Stamp(ctx context.Context, schema domain.NounSchema, kind string, props map[string]any) {
	if pane, _ := Of(ctx); pane != "" && domain.AutoPaneRecord(kind, schema) && strings.TrimSpace(domain.FormatValue(props["paneId"])) == "" {
		props["paneId"] = pane
	}
}

// Note keeps a new record that belongs to a pane for the action that made it.
func Note(ctx context.Context, schema domain.NounSchema, rec domain.Record) {
	if s, _ := ctx.Value(scopeKey{}).(*Scope); domain.AutoPaneRecord(rec.Kind, schema) && strings.TrimSpace(rec.StringProp("paneId")) != "" {
		s.add(rec.Clone())
	}
}

// Close ends the action and gives the records it made. What a goroutine makes later is not kept.
func (s *Scope) Close() []domain.Record {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	made := s.made
	s.made, s.closed = nil, true
	return made
}

func (s *Scope) add(rec domain.Record) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.made = append(s.made, rec)
	}
}

func (s *Scope) paneID() string {
	if s == nil {
		return ""
	}
	return s.pane
}
