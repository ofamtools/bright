package domain

import (
	"crypto/rand"
	"encoding/hex"
)

// NewID returns a random ID for a record of kind, like "pane-3f9a1c2e". It does
// not know which IDs exist; use Store.NewPaneID for a pane that may be stored.
func NewID(kind string) string {
	var b [4]byte
	_, _ = rand.Read(b[:]) // crypto/rand never returns an error
	return kind[:min(len(kind), 4)] + "-" + hex.EncodeToString(b[:])
}
