package domain

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

func TestWhenAStepIsAskedHowItGoes(t *testing.T) {
	times := func(props map[string]any) (out string) {
		f := readCheckIns(Record{Props: props})
		for at := time.Duration(0); at < 55*time.Minute; {
			q := f.Next(at)
			mark := ""
			if q.After == 0 {
				return out
			}
			if q.Long {
				mark = "!"
			}
			if q.Stuck {
				mark = "?"
			}
			if last, ok := f.Last(q.After + time.Second); !ok || last != q {
				t.Errorf("%v: the last one by %v is %+v, not %+v", props, q.After, last, q)
			}
			at = q.After
			out += fmt.Sprintf("%d%s ", int(at.Minutes()), mark)
		}
		return out
	}
	for want, props := range map[string]map[string]any{
		"10 20 30! 40? 50? 60? ": nil,
		"5 50! 57! ":             {"askDoneAfter": []any{5.0, 80.0}, "askLongAfter": 50, "askLongEvery": 7, "askStuckAfter": 0},
		"7 15 30! 40? 50? 60? ":  {"askDoneAfter": "15, 7"},
		"30! 40! 48? ":           {"askDoneAfter": []any{}, "askStuckAfter": 48, "askStuckEvery": 0},
		"10 15? 35? 55? ":        {"askStuckAfter": 15, "askStuckEvery": 20},
	} {
		if got := times(props); fmt.Sprint(got) != want && got+" " != want {
			t.Errorf("%v: %q, want %q", props, got, want)
		}
	}
	if q, ok := (CheckInFields{}).Last(9 * time.Minute); ok {
		t.Errorf("before the first one there is none: %+v", q)
	}
	// A step that is written in a pipeline keeps "ask none" when it is saved and read again.
	raw, _ := json.Marshal(StepFields{CheckInFields: CheckInFields{AskDoneAfter: []int{}}})
	var back StepFields
	if err := json.Unmarshal(raw, &back); err != nil || back.Next(0).After != 30*time.Minute {
		t.Errorf("%s: %+v %v", raw, back, err)
	}
}
