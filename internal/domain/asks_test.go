package domain

import "testing"

func TestOnlyOpenDecisionsNeedTheOwner(t *testing.T) {
	type props = map[string]any
	for _, tc := range []struct {
		name, id string
		props    props
		kind     string
		needs    bool
	}{
		{"asked by an agent", "ques-1", props{"direction": "from_agent", "status": "open"}, AskDecision, true},
		{"answered", "ques-1", props{"direction": "from_agent", "status": "answered"}, AskDecision, false},
		{"archived", "ques-1", props{"direction": "from_agent", "status": "open", "archived": true}, AskDecision, false},
		{"asked by the owner", "ques-1", props{"questionKind": "my_question", "status": "open"}, AskQuestion, false},
		{"the kind was filled in", "ques-1", props{"questionKind": "for_me", "direction": "from_user", "status": "open"}, AskQuestion, false},
		{"read off the screen", "qst-0a1b2c3d", props{"direction": "from_agent", "status": "open"}, AskOffScreen, false},
		{"an empty list of choices", "qst-0a1b2c3d", props{"direction": "from_agent", "status": "open", "choices": "[]"}, AskOffScreen, false},
		{"from a question tool", "qst-0a1b2c3d", props{"direction": "from_agent", "status": "open", "source": "hook"}, AskDecision, true},
		{"an ID that somebody chose", "qst-agent-03", props{"direction": "from_agent", "status": "open"}, AskDecision, true},
		{"with choices", "qst-0a1b2c3d", props{"direction": "from_agent", "status": "open", "choices": []any{"A", "B"}}, AskDecision, true},
	} {
		q := Record{Kind: "question", ID: tc.id, Props: tc.props}
		if kind, needs := AskKind(q), NeedsAnswer(q); kind != tc.kind || needs != tc.needs {
			t.Errorf("%s: %s, needs the owner %v; want %s, %v", tc.name, kind, needs, tc.kind, tc.needs)
		}
	}
}
