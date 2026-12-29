package fable

import "ofam.dev/mabuchii/internal/proto"

func agentSet() proto.Set {
	return set("create-agent-tui", "Agent TUI", "Scrollback",
		"Everything is a transcript: one indented column that streams, tool calls in the skill's display modes, and its three prompt styles instead of panels and chrome.",
		func() proto.Component {
			return mk(proto.KindPage, "Agent session", "Ask something and watch a turn stream: tool calls, reply, token usage.", newAgentPage())
		},
		func() proto.Component {
			return mk(proto.KindList, "Saved sessions", "Pick a conversation to resume; peek at its last exchange, filter, delete.", newAgentList())
		},
		func() proto.Component {
			return mk(proto.KindRecord, "Turn inspector", "One finished turn shown in each tool display mode, with expandable output.", newAgentRecord())
		},
		func() proto.Component {
			return mk(proto.KindForm, "Scaffold checklist", "The skill's own checklist: toggle tools and styles and watch the preview follow.", newAgentForm())
		},
		func() proto.Component {
			return mk(proto.KindOverlay, "Slash menu", "Menus open inline above the prompt: / commands, the model picker, shell approval.", newAgentOverlay())
		},
		func() proto.Component {
			return mk(proto.KindFeedback, "Run monitor", "A live run against its step and cost limits, in the three loader styles.", newAgentFeedback())
		},
	)
}
