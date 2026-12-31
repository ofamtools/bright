package store

import (
	"context"
	"errors"

	"ofam.dev/mabuchii/internal/domain"
)

const (
	keepsTypingLabel = "Keeps Messages Typed While It Works"
	keepsTypingHelp  = "On: a message that is typed in and sent while this program works is kept, and the agent reads it at its next pause or when its turn ends. Mabuchii then asks an agent that works for long without a break. Off: Mabuchii does not type then, and tells you instead."
	alsoAtWorkHelp   = "Does not wait until the agent is free, if its program keeps what is typed while it works"
)

// seedTypingAtWork gives the agent programs of an older database the field that says if they keep
// what is typed while they work. It fills it in once, and only where nobody set it.
func seedTypingAtWork(ctx context.Context, s *Store) error {
	if err := addProperties(ctx, s, "harness", []map[string]any{
		{"name": domain.KeepsTyping, "label": keepsTypingLabel, "type": string(domain.PropBool), "description": keepsTypingHelp},
	}); err != nil {
		return err
	}
	_, err := ApplySeedBatchOnce(ctx, s, "harness-keeps-typing-v1", "Which Agent Programs Keep Messages Typed While They Work", "1", func() (int, error) {
		n := 0
		for id, usual := range defaultHarnesses() {
			ref := domain.Ref{Kind: "harness", ID: id}
			rec, err := s.Get(ctx, ref)
			if errors.Is(err, ErrNotFound) {
				continue
			}
			if err != nil {
				return n, err
			}
			if _, has := rec.Props[domain.KeepsTyping]; has {
				continue
			}
			if _, err := s.Patch(ctx, ref, map[string]any{domain.KeepsTyping: usual[domain.KeepsTyping]}); err != nil {
				return n, err
			}
			n++
		}
		return n, nil
	})
	return err
}
