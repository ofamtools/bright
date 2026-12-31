package store

import (
	"context"

	"ofam.dev/mabuchii/internal/domain"
)

const checkInSchema = `
CREATE INDEX IF NOT EXISTS idx_check_ins_open ON records(created_at)
	WHERE kind='check_in' AND json_extract(props_json,'$.state') IN ('planned','waiting');
CREATE INDEX IF NOT EXISTS idx_check_ins_token ON records(json_extract(props_json,'$.token')) WHERE kind='check_in';
`

// OpenCheckIns lists the check-ins that are still to come, the oldest first.
func (s *Store) OpenCheckIns(ctx context.Context) ([]domain.Record, error) {
	return s.checkIns(ctx, `json_extract(props_json,'$.state') IN ('planned','waiting')`)
}

// CheckInsOf lists the check-ins of one agent on one step, the oldest first.
func (s *Store) CheckInsOf(ctx context.Context, token string) ([]domain.Record, error) {
	return s.checkIns(ctx, `json_extract(props_json,'$.token')=?`, token)
}

func (s *Store) checkIns(ctx context.Context, where string, args ...any) ([]domain.Record, error) {
	ids, err := s.recordIDs(ctx, `SELECT id FROM records WHERE kind='check_in' AND `+where+` ORDER BY rtrim(created_at,'Z'), rowid`, args...)
	if err != nil {
		return nil, err
	}
	out := make([]domain.Record, 0, len(ids))
	for _, id := range ids {
		if rec, err := s.Get(ctx, domain.Ref{Kind: "check_in", ID: id}); err == nil {
			out = append(out, rec)
		}
	}
	return out, nil
}

// checkInNoun is what Mabuchii asks the agent of a step that takes long, and what the agent says.
func checkInNoun() domain.NounSchema {
	return domain.NounSchema{
		Kind: "check_in", LabelProp: "title", Plural: "Check-ins", Icon: "◔", Color: "amber",
		Description: "How it goes with a step of a run: when Mabuchii asks its agent, and what the agent says.",
		Columns:     []string{"title", "state", "doing", "holdup", "left"},
		Properties: []domain.PropertySpec{
			{Name: "title", Type: domain.PropString},
			{Name: "state", Type: domain.PropEnum, Options: domain.CheckInStates(), Default: domain.CheckInPlanned},
			{Name: "runId", Type: domain.PropRef, TargetKind: "run"},
			{Name: "stepId", Type: domain.PropRef, TargetKind: "step"},
			{Name: "paneId", Type: domain.PropRef, TargetKind: "pane"},
			{Name: "taskId", Type: domain.PropRef, TargetKind: "task"},
			{Name: "number", Type: domain.PropInt},
			{Name: "startedAt", Label: "Step Started", Type: domain.PropDateTime},
			{Name: "since", Label: "Next After", Type: domain.PropDateTime, Description: "The next question is the first one after this"},
			{Name: "dueAt", Label: "Asks At", Type: domain.PropDateTime, Description: "Empty: Mabuchii does not ask"},
			{Name: "text", Label: "Question", Type: domain.PropText},
			{Name: "wantsAnswer", Label: "Wants an Answer", Type: domain.PropBool},
			{Name: "asksIfStuck", Label: "Asks If It Is Stuck", Type: domain.PropBool},
			{Name: "askedAtWork", Label: "Asked While It Worked", Type: domain.PropBool, Description: "Typed in while the agent worked. It reads that at its next pause"},
			{Name: "freeAt", Label: "Could Read It At", Type: domain.PropDateTime, Description: "The first break of the agent after a question that was typed in while it worked"},
			{Name: "toldBusy", Label: "You Heard That It Is Busy", Type: domain.PropBool, Description: "You were told that the agent has not read this yet"},
			{Name: "notAsked", Label: "Could Not Be Asked", Type: domain.PropBool, Description: "The agent worked without a break and could not be asked. You were told"},
			{Name: "restFrom", Label: "Let It Go On From", Type: domain.PropDateTime, Description: "When you let the agent go on, so a sleep before that does not lengthen the rest"},
			{Name: "restUntil", Label: "Let It Go On Until", Type: domain.PropDateTime, Description: "You let the agent go on, so Mabuchii asks nothing before this"},
			{Name: "slept", Label: "Computer Slept", Type: domain.PropJSON, Description: "When the computer slept during the step. That time does not count as waiting"},
			{Name: "messageId", Type: domain.PropRef, TargetKind: "message"},
			{Name: "askedAt", Type: domain.PropDateTime},
			{Name: "answeredAt", Type: domain.PropDateTime},
			{Name: "doing", Type: domain.PropText},
			{Name: "holdup", Label: "Holds It Up", Type: domain.PropText},
			{Name: "left", Label: "Still to Do", Type: domain.PropText},
			{Name: "stuck", Type: domain.PropBool, Description: "It cannot go on, or needs something from you"},
			{Name: "decisionId", Label: "Asked You", Type: domain.PropRef, TargetKind: "decision"},
			{Name: "note", Type: domain.PropString},
			{Name: "token", Label: "Step Token", Type: domain.PropString, Description: "Tells apart the agents that had the step one after the other"},
		},
	}
}

// seedStepCheckIns adds the fields for check-ins to the steps of an older database.
func seedStepCheckIns(ctx context.Context, s *Store) error {
	usual := domain.DefaultCheckIns()
	return addProperties(ctx, s, "step", []map[string]any{
		{"name": "noCheckIns", "label": "No Check-ins", "type": string(domain.PropBool), "description": "Mabuchii does not ask the agent how it goes"},
		{"name": "askDoneAfter", "label": "Asks If Done After", "type": string(domain.PropJSON), "default": usual.AskDoneAfter, "unit": "minutes", "description": "Minutes, such as [10, 20]. Those after the other question begins do not count. [] asks none"},
		{"name": "askDoneText", "label": "Question If Done", "type": string(domain.PropText), "default": usual.AskDoneText, "description": "Mabuchii adds the command to hand in with"},
		{"name": "askLongAfter", "label": "Asks What Takes So Long After", "type": string(domain.PropInt), "default": usual.AskLongAfter, "unit": "minutes"},
		{"name": "askLongEvery", "label": "And Then Every", "type": string(domain.PropInt), "default": usual.AskLongEvery, "unit": "minutes"},
		{"name": "askLongText", "label": "Question What Takes So Long", "type": string(domain.PropText), "default": usual.AskLongText, "description": "Mabuchii adds the command to answer with. Without an answer you hear of it. It goes to an agent at work as well, if its program keeps what is typed then"},
		{"name": "askStuckAfter", "label": "Asks If It Is Stuck After", "type": string(domain.PropInt), "default": *usual.AskStuckAfter, "unit": "minutes", "description": "From then on this takes the place of the question what takes so long. 0: never"},
		{"name": "askStuckEvery", "label": "And Then Again Every", "type": string(domain.PropInt), "default": *usual.AskStuckEvery, "unit": "minutes", "description": "0: only once"},
		{"name": "askStuckText", "label": "Question If It Is Stuck", "type": string(domain.PropText), "default": usual.AskStuckText, "description": "Mabuchii adds how to send a stuck status, and how to answer if it is not stuck"},
		{"name": "askStuckAgain", "label": "After You Let It Go On, Rests For", "type": string(domain.PropInt), "default": *usual.AskStuckAgain, "unit": "minutes", "description": "So long Mabuchii asks nothing. 0: it asks at the next usual time"},
	})
}
