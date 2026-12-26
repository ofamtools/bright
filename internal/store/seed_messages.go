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
			{Name: "questionPaneId", Label: "Question Seen In", Type: domain.PropRef, TargetKind: "pane"},
			{Name: "toShell", Label: "For a Plain Shell", Type: domain.PropBool},
			{Name: domain.AlsoAtWork, Label: "Also While It Works", Type: domain.PropBool, Description: alsoAtWorkHelp},
			{Name: domain.SentAtWork, Label: "Went Out While It Worked", Type: domain.PropBool},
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

const messageQueueHelp = "What happens to a text that an agent or a schedule sends to a pane. ask: it waits for your okay. when away: it goes by itself once the agent is done, its input box is empty and you are not typing or clicking in that pane. off: it is typed in at once, also into your unsent text. messageQueue on a pane overrides this."

func messageSettings() map[string]map[string]any {
	return map[string]map[string]any{
		domain.MessageQueueSetting: {
			"title": "Messages to Panes", "value": domain.QueueAway, "valueType": "enum", "category": "agents",
			"options":     []string{domain.QueueAsk, domain.QueueAway, domain.QueueOff},
			"description": messageQueueHelp,
		},
		domain.LetMessagesSetting: {
			"title": "Let Messages Through Until I Am Back", "value": false, "valueType": "bool", "category": "agents",
			"description": "Send messages without asking while you are away. It turns itself off when you come back. Your unsent text still stops them.",
		},
		domain.SetDraftAsideSetting: {
			"title": "Set Your Draft Aside While You Are Away", "value": true, "valueType": "bool", "category": "agents",
			"description": "After ten minutes without you, a half-typed prompt no longer stops the messages for that agent. Bright saves your text, sends the messages, and puts your text back. Only if it knows the text exactly. Off: the messages wait for you.",
		},
		domain.ShellLimitSetting: {
			"title": "Ask Again for a Plain Shell After (minutes)", "value": 60, "valueType": "int", "category": "agents",
			"description": "A message that waited this long for a pane where only a shell runs needs your okay again, so that an old text is not typed in when something else runs there. 0: never ask again.",
		},
		domain.CheckerSetting: {
			"title": "Check Messages Between Agents", "value": domain.CheckerOff, "valueType": "enum", "category": "agents",
			"options":     []string{domain.CheckerOff, domain.CheckerFlag, domain.CheckerOn},
			"description": "off: nobody checks. flag only: plain rules mark strange messages for you, every message goes, and it costs nothing. on: messages with a secret, with an okay of yours that you never gave, or that ask to destroy something or to pay or publish in your name are held for you; a small model reads only those that a rule found. At most five are held in an hour, secrets not counted. Press g n to see them. Agents are not told about it.",
		},
		domain.CheckerModelSetting: {
			"title": "Model That Checks Messages", "value": "haiku", "valueType": "string", "category": "agents",
			"description": checkerModelHelp,
		},
		domain.CheckerHarnessSetting: {
			"title": "Program That Checks Messages", "value": domain.AnyProgram, "valueType": "string", "category": "agents",
			"description": "The program that reads a message when a rule suspects something. auto: the first that may do it, in the order of the setting Helpers: Order of Programs. Its record on Config › Programs says how it is asked.",
		},
		domain.PaneQueueThemeSetting: {
			"title": "Theme for a Pane With Messages", "value": QueueTheme, "valueType": "ref", "targetKind": "theme", "category": "appearance",
			"description": "The accent of this theme is the border and its background is the background of a pane with messages. Empty changes neither; the count stays.",
		},
	}
}

// seedPaneQueueProp adds the properties for messages, also to the nouns of an older database.
func seedPaneQueueProp(ctx context.Context, s *Store) error {
	if err := addProperties(ctx, s, "message", []map[string]any{
		{"name": "questionPaneId", "label": "Question Seen In", "type": string(domain.PropRef), "targetKind": "pane"},
		{"name": "toShell", "label": "For a Plain Shell", "type": string(domain.PropBool)},
		{"name": domain.AlsoAtWork, "label": "Also While It Works", "type": string(domain.PropBool), "description": alsoAtWorkHelp},
		{"name": domain.SentAtWork, "label": "Went Out While It Worked", "type": string(domain.PropBool)},
	}); err != nil {
		return err
	}
	return addProperties(ctx, s, "pane", []map[string]any{
		{"name": "messageQueue", "type": string(domain.PropEnum), "options": []string{domain.QueueAsk, domain.QueueAway, domain.QueueOff}},
		{"name": domain.SavedDraft, "type": string(domain.PropText)},
	})
}

func addProperties(ctx context.Context, s *Store, noun string, specs []map[string]any) error {
	rec, err := s.Get(ctx, domain.Ref{Kind: "noun", ID: noun})
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	props, ok := rec.Props["properties"].([]any)
	if !ok {
		return nil
	}
	have := len(props)
	for _, spec := range specs {
		if _, has := rec.NounSchema().PropertySpec(spec["name"].(string)); !has {
			props = append(props, spec)
		}
	}
	if len(props) == have {
		return nil
	}
	_, err = s.Patch(ctx, rec.Ref(), map[string]any{"properties": props})
	return err
}

// seedMessagesWhenAway moves a database from the first default, ask, to the new one. A setting
// that was ever changed is a choice of the user and stays.
func seedMessagesWhenAway(ctx context.Context, s *Store) error {
	_, err := ApplySeedBatchOnce(ctx, s, "messages-when-away-v1", "Messages Go While You Are Away", "1", func() (int, error) {
		ref := domain.Ref{Kind: "setting", ID: domain.MessageQueueSetting}
		rec, err := s.Get(ctx, ref)
		if err != nil || rec.StringProp("value") != domain.QueueAsk {
			return 0, err
		}
		if changed, err := s.wasChanged(ctx, ref); err != nil || changed {
			return 0, err
		}
		_, err = s.Patch(ctx, ref, map[string]any{"value": domain.QueueAway, "description": messageQueueHelp})
		return 1, err
	})
	return err
}

// wasChanged reports whether a record was edited after it was made.
func (s *Store) wasChanged(ctx context.Context, ref domain.Ref) (bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	db, err := s.openDBLocked()
	if err != nil {
		return false, err
	}
	var n int
	err = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM events WHERE ref_kind=? AND ref_id=? AND kind='record.updated'`, ref.Kind, ref.ID).Scan(&n)
	return n > 0, err
}
