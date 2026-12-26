package store

import (
	"context"
	"time"

	"bright/internal/domain"
)

func turnTextSettings() map[string]map[string]any {
	return map[string]map[string]any{
		domain.TurnTextSetting: {
			"title": "Text of Agent Turns", "value": domain.TurnTextAgent, "valueType": "enum", "category": "signals",
			"options":     []string{domain.TurnTextAgent, domain.TurnTextScreen},
			"description": "agent: whole prompts and answers, from what the agent reports (hooks) or saves (its conversation files); the screen only when there is nothing else. screen: only what can be read off the screen, which cuts long answers.",
		},
	}
}

// turnTextProps say how complete the texts of a turn are and where they come from.
func turnTextProps() []map[string]any {
	return []map[string]any{
		{"name": domain.TextStateProp, "type": string(domain.PropEnum), "options": []string{domain.TextOpen, domain.TextWhole, domain.TextScreen}},
		{"name": "wholeAt", "type": string(domain.PropString)},
		{"name": "answeredWith", "type": string(domain.PropRef), "targetKind": "turn"},
		{"name": "promptSource", "type": string(domain.PropString)},
		{"name": "captureSource", "type": string(domain.PropString)},
		{"name": "sessionId", "type": string(domain.PropString)},
		{"name": "transcriptPath", "type": string(domain.PropPath)},
	}
}

type createdKey struct{}

// CreatedAt gives a record made with the returned context the time that it is about, for
// something that happened before Bright saw it.
func CreatedAt(ctx context.Context, at time.Time) context.Context {
	return context.WithValue(ctx, createdKey{}, at)
}

func createdNow(ctx context.Context) time.Time {
	if at, ok := ctx.Value(createdKey{}).(time.Time); ok && !at.IsZero() {
		return at.UTC()
	}
	return time.Now().UTC()
}
