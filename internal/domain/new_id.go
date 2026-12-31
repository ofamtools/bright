package domain

import (
	"crypto/rand"
	"encoding/hex"
	"regexp"
	"strings"
	"unicode"
)

// NewID returns a random ID for a record of kind, like "pane-3f9a1c2e". It does
// not know which IDs exist; use Store.NewPaneID for a pane that may be stored.
func NewID(kind string) string {
	var b [4]byte
	_, _ = rand.Read(b[:]) // crypto/rand never returns an error
	return newIDPrefix(kind) + "-" + hex.EncodeToString(b[:])
}

func newIDPrefix(kind string) string { return kind[:min(len(kind), 4)] }

// madeID is the form of the IDs that Mabuchii makes: a prefix and at least 8 hex digits, and for
// some a number after them, like "entry-10ce8a853e18b3fd-1".
var madeID = regexp.MustCompile(`^(.+?)-[0-9a-f]{8,}(-[0-9]+)?$`)

// NamesID reports whether query can only mean one certain record of kind: it is written
// "kind:id", or has the form of an ID that Mabuchii makes for this kind. Not every kind has the
// prefix of NewID, so those of its records count too. A word such as "pane-list" is no ID.
func NamesID(kind, query string, records []Record) bool {
	id, qualified := strings.CutPrefix(strings.ToLower(strings.TrimSpace(query)), strings.ToLower(kind)+":")
	if qualified {
		return id != "" && !strings.ContainsFunc(id, unicode.IsSpace)
	}
	form := madeID.FindStringSubmatch(id)
	if form == nil {
		return false
	}
	prefix := form[1]
	if prefix == kind || prefix == newIDPrefix(kind) {
		return true
	}
	for _, rec := range records {
		if !strings.HasPrefix(rec.ID, prefix+"-") {
			continue
		}
		if of := madeID.FindStringSubmatch(rec.ID); of != nil && of[1] == prefix {
			return true
		}
	}
	return false
}
