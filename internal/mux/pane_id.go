package mux

import (
	"context"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// PaneIDSource makes IDs for new panes, such as (*store.Store).NewPaneID.
type PaneIDSource func(ctx context.Context) (string, error)

// SetPaneIDSource replaces the default source, which knows only this
// multiplexer's panes. A multiplexer whose panes are stored needs the store's.
func (m *Multiplexer) SetPaneIDSource(src PaneIDSource) {
	m.mu.Lock()
	m.idSource = src
	m.mu.Unlock()
}

func randomPaneID(context.Context) (string, error) { return domain.NewID("pane"), nil }

// claimPaneID returns the ID for a pane being spawned: the given one, or a new
// one that this multiplexer has never used. IDs stay claimed after the pane is
// closed, because its record may not be stored yet.
func (m *Multiplexer) claimPaneID(given string) (string, error) {
	if strings.TrimSpace(given) != "" {
		m.mu.Lock()
		m.claimed[given] = true
		m.mu.Unlock()
		return given, nil
	}
	m.mu.RLock()
	next := m.idSource
	m.mu.RUnlock()
	for {
		id, err := next(context.Background())
		if err != nil {
			return "", err
		}
		if m.claimIfUnused(id) {
			return id, nil
		}
	}
}

func (m *Multiplexer) claimIfUnused(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, live := m.panes[id]; live || m.claimed[id] {
		return false
	}
	m.claimed[id] = true
	return true
}
