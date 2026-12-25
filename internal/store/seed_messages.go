package store

import (
	"context"
	"errors"

	"bright/internal/domain"
)

// messageNoun is a text for a pane that did not go there at once.
func messageNoun() domain.NounSchema {
	return domain.NounSchema{
		Kind:        "message",
		LabelProp:   "title",
		Plural:      "Messages",
		Icon:        "✉",
		Color:       "gold",
		Description: "Texts for a pane that wait for your okay, for an empty input box, or for the end of the agent's turn.",
		MinorMode:   "minor.message",
		Columns:     []string{"title", "from", "paneId", "state", "arrivedAt", "taskId"},
		Properties: []domain.PropertySpec{
			{Name: "title", Type: domain.PropString},
			{Name: "from", Type: domain.PropString},
			{Name: "fromPaneId", Type: domain.PropRef, TargetKind: "pane"},
			{Name: "paneId", Type: domain.PropRef, TargetKind: "pane"},
			{Name: "text", Type: domain.PropText},
			{Name: "submit", Type: domain.PropBool, Default: true},
			{Name: "state", Type: domain.PropEnum, Options: []string{domain.MessageWaiting, domain.MessageApproved, domain.MessageSent, domain.MessageDropped}, Default: domain.MessageWaiting},
			{Name: "taskId", Type: domain.PropRef, TargetKind: "task"},
			{Name: "laneId", Type: domain.PropRef, TargetKind: "lane"},
			{Name: "answerTo", Type: domain.PropRef, TargetKind: "message"},
			{Name: "replyToTurnId", Type: domain.PropRef, TargetKind: "turn"},
			{Name: "turnId", Type: domain.PropRef, TargetKind: "turn"},
			{Name: "arrivedAt", Type: domain.PropDateTime},
			{Name: "approvedAt", Type: domain.PropDateTime},
			{Name: "sentAt", Type: domain.PropDateTime},
			{Name: "note", Type: domain.PropString},
			{Name: "feed", Label: "Goes Into Feed", Type: domain.PropBool, Default: true},
			{Name: "batchId", Label: "Questionnaire", Type: domain.PropString},
		},
	}
}

func withMessageMode(modes map[string]map[string]any) map[string]map[string]any {
	modes["minor.message"] = map[string]any{
		"title":       "Message Mode",
		"targetKind":  "message",
		"enabled":     true,
		"priority":    75,
		"description": "Message actions: give the okay, let it wait, edit it, drop it.",
	}
	return modes
}

// QueueTheme is the theme for a pane with messages. Its accent is the border. It must differ
// from the focus colour, which means only focus.
const QueueTheme = "waiting-messages"

func withQueueTheme(themes map[string]map[string]any) map[string]map[string]any {
	themes[QueueTheme] = map[string]any{
		"title":   "Waiting Messages",
		"bg":      "#1D1A0C",
		"surface": "#2B2610",
		"accent":  "#FACC15",
		"focus":   "#FF2E97",
		"focusBg": "#341433",
		"text":    "#F5F1DC",
		"muted":   "#8A8468",
	}
	return themes
}

func messageSettings() map[string]map[string]any {
	return map[string]map[string]any{
		domain.MessageQueueSetting: {
			"title": "Messages to Panes", "value": domain.QueueAsk, "valueType": "enum", "category": "agents",
			"options":     []string{domain.QueueAsk, domain.QueueAway, domain.QueueOff},
			"description": "What happens to a text that an agent or a schedule sends to a pane. ask: it waits for your okay. when away: it goes by itself while you are not in the pane, its input box is empty and the agent is done. off: it is typed in at once, also into your unsent text. messageQueue on a pane overrides this.",
		},
		domain.LetMessagesSetting: {
			"title": "Let Messages Through Until I Am Back", "value": false, "valueType": "bool", "category": "agents",
			"description": "Send messages without asking while you are away. It turns itself off when you come back. Your unsent text still stops them.",
		},
		domain.PaneQueueThemeSetting: {
			"title": "Theme for a Pane With Messages", "value": QueueTheme, "valueType": "ref", "targetKind": "theme", "category": "appearance",
			"description": "The accent of this theme is the border and its background is the background of a pane with messages. Empty changes neither; the count stays.",
		},
	}
}

// seedPaneQueueProp adds the pane's own queue mode, also to the noun of an older database.
func seedPaneQueueProp(ctx context.Context, s *Store) error {
	rec, err := s.Get(ctx, domain.Ref{Kind: "noun", ID: "pane"})
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	props, ok := rec.Props["properties"].([]any)
	if _, has := rec.NounSchema().PropertySpec("messageQueue"); has || !ok {
		return nil
	}
	_, err = s.Patch(ctx, rec.Ref(), map[string]any{"properties": append(props, map[string]any{
		"name": "messageQueue", "type": string(domain.PropEnum), "options": []string{domain.QueueAsk, domain.QueueAway, domain.QueueOff},
	})})
	return err
}
