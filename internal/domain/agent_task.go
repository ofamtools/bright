package domain

import (
	"slices"
	"strings"
)

const (
	AgentTasksAutoExtractSetting   = "agent_tasks.auto_extract"
	AgentTasksCallsPerHourSetting  = "agent_tasks.calls_per_hour"
	AgentTasksIntervalSecSetting   = "agent_tasks.interval_sec"
	AgentTasksBatchMaxTurnsSetting = "agent_tasks.batch_max_turns"
)

// AgentTaskStatus reports what an agent said about a request.
type AgentTaskStatus string

const (
	AgentTaskRequested AgentTaskStatus = "requested"
	AgentTaskWorking   AgentTaskStatus = "working"
	AgentTaskBlocked   AgentTaskStatus = "blocked"
	AgentTaskNeedsYou  AgentTaskStatus = "needs_you"
	AgentTaskInReview  AgentTaskStatus = "in_review"
	AgentTaskHandedIn  AgentTaskStatus = "handed_in"
	AgentTaskDone      AgentTaskStatus = "done"
	AgentTaskFailed    AgentTaskStatus = "failed"
	AgentTaskCancelled AgentTaskStatus = "cancelled"
)

// AgentTaskStatuses is the vocabulary of the extraction prompt and reply.
func AgentTaskStatuses() []string {
	return []string{
		string(AgentTaskRequested), string(AgentTaskWorking), string(AgentTaskBlocked),
		string(AgentTaskNeedsYou), string(AgentTaskInReview), string(AgentTaskHandedIn),
		string(AgentTaskDone), string(AgentTaskFailed), string(AgentTaskCancelled),
	}
}

// AgentTaskEvidence keeps the original request and a location in its source turn.
type AgentTaskEvidence struct {
	TurnID    string     `json:"turnId"`
	PaneID    string     `json:"paneId"`
	At        string     `json:"at"`
	Prompt    string     `json:"prompt"`
	Quote     string     `json:"quote"`
	Highlight string     `json:"highlight"`
	Part      *TopicPart `json:"part,omitempty"`
}

// NewAgentTaskEvidence anchors only verbatim excerpts, with Topics' byte offsets
// into the original text rather than the shortened text sent to the helper.
func NewAgentTaskEvidence(turnID, paneID, at, prompt, response, highlight string) AgentTaskEvidence {
	e := AgentTaskEvidence{TurnID: turnID, PaneID: paneID, At: at, Prompt: prompt}
	if strings.TrimSpace(highlight) == "" {
		return e
	}
	for _, source := range []struct{ field, text string }{{"prompt", prompt}, {"response", response}} {
		if start := strings.Index(source.text, highlight); start >= 0 {
			part := NewTopicPart(source.field, source.text, start, start+len(highlight))
			e.Part, e.Highlight, e.Quote = &part, highlight, highlight
			break
		}
	}
	return e
}

// AgentTaskUpdate is one entry in an agent task's progress history.
type AgentTaskUpdate struct {
	At      string          `json:"at"`
	TurnID  string          `json:"turnId"`
	PaneID  string          `json:"paneId"`
	Status  AgentTaskStatus `json:"status"`
	Summary string          `json:"summary"`
}

func ParseAgentTaskEvidence(rec Record) []AgentTaskEvidence {
	return parseJSONSliceProp[AgentTaskEvidence](rec.Props["evidence"])
}

func ParseAgentTaskUpdates(rec Record) []AgentTaskUpdate {
	return parseJSONSliceProp[AgentTaskUpdate](rec.Props["updates"])
}

// MergeAgentTaskUpdate returns a patch, or nil for a replay. A delayed exchange
// fills out the history without rolling back the newer request or status.
func MergeAgentTaskUpdate(rec Record, request string, evidence AgentTaskEvidence, update AgentTaskUpdate) map[string]any {
	entries := ParseAgentTaskEvidence(rec)
	updates := ParseAgentTaskUpdates(rec)
	patch := make(map[string]any)
	if !slices.ContainsFunc(entries, func(e AgentTaskEvidence) bool { return e.TurnID == evidence.TurnID }) {
		entries = append(entries, evidence)
		slices.SortStableFunc(entries, func(a, b AgentTaskEvidence) int {
			return parseTimestamp(a.At).Compare(parseTimestamp(b.At))
		})
		patch["evidence"] = entries
	}
	if !slices.ContainsFunc(updates, func(u AgentTaskUpdate) bool { return u.TurnID == update.TurnID }) {
		updates = append(updates, update)
		slices.SortStableFunc(updates, func(a, b AgentTaskUpdate) int {
			return parseTimestamp(a.At).Compare(parseTimestamp(b.At))
		})
		patch["updates"] = updates
		if updates[len(updates)-1].TurnID == update.TurnID {
			patch["agentStatus"] = string(update.Status)
			patch["lastTurnId"] = update.TurnID
			if request = strings.TrimSpace(request); request != "" {
				patch["request"] = request
			}
		}
	}
	if len(patch) == 0 {
		return nil
	}
	return patch
}
