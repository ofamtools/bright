package domain

// TurnTextSetting says where the texts of agent turns come from.
const (
	TurnTextSetting = "signals.turn_text"
	TurnTextAgent   = "agent"
	TurnTextScreen  = "screen"
)

// The property textState of a turn says how far its texts can be trusted.
const (
	TextStateProp = "textState"
	TextOpen      = "open"   // the agent is at work, or Bright still looks for its texts
	TextWhole     = "whole"  // finished; the agent has all of prompt and answer: stored, or in its file
	TextScreen    = "screen" // finished, but read off the screen: maybe cut
)

// The properties promptSource and captureSource say who gave the prompt and the answer.
const (
	FromHook       = "hook"
	FromTranscript = "transcript"
	FromScreen     = "vt"
)

// TurnIsWhole reports whether a turn is finished and its whole texts can be had. They are not
// always stored: turntext.Whole gives them. The property wholeAt has the time; an agent that
// goes on later makes the turn whole again.
func TurnIsWhole(turn Record) bool { return turn.StringProp(TextStateProp) == TextWhole }

// AnswerFromAgent reports whether the agent itself gave the answer, whole and in Markdown.
func AnswerFromAgent(turn Record) bool { return fromAgent(turn.StringProp("captureSource")) }

// PromptFromAgent reports whether the agent itself gave the prompt.
func PromptFromAgent(turn Record) bool { return fromAgent(turn.StringProp("promptSource")) }

func fromAgent(source string) bool { return source == FromHook || source == FromTranscript }
