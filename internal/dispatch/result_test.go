package dispatch

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

// Whether Done was set decides, not what is in it. Programs get both as data.
func TestResultAnswer(t *testing.T) {
	var none []domain.Record
	list := []string{"a"}
	for name, c := range map[string]struct {
		res    Result
		answer bool
	}{
		"answer":              {Result{Data: list}, true},
		"an empty list":       {Result{Data: none}, true},
		"done":                {Result{Done: list}, false},
		"done, but nothing":   {Result{Done: none}, false},
		"both with one value": {Result{Data: list, Done: list}, false},
		"only a message":      {Result{Message: "Hello"}, false},
	} {
		res := c.res.told()
		if _, answer := res.Answer(); answer != c.answer {
			t.Errorf("%s: answer is %v", name, answer)
		}
		if res.Data == nil && name != "only a message" {
			t.Errorf("%s: programs get no data", name)
		}
	}
}

func TestPrintedRowsAreAnAnswer(t *testing.T) {
	for out, answer := range map[string]bool{"": false, "  \n": false, "started 3 jobs\n": false, "one\ntwo\n": true, `{"a":1}`: true, "[]": true} {
		data := map[string]any{"stdout": out}
		if parsed, ok := tryParseJSON(out); ok {
			data["json"] = parsed
		}
		res := printed(Result{Message: "Ran it"}, data)
		if _, got := res.Answer(); got != answer {
			t.Errorf("%q: answer is %v", out, got)
		}
		if one := strings.TrimSpace(out); !answer && one != "" && !strings.Contains(res.Message, one) {
			t.Errorf("%q is lost: %q", out, res.Message)
		}
	}
}

// Records of an older Mabuchii, and extensions, may still say "answers". That means nothing now.
func TestOldMarkIsNoMark(t *testing.T) {
	disp, st := newExtensionTestDispatcher(t)
	if _, err := st.Create(t.Context(), "verb", "old.star", map[string]any{"actionId": "old.star", "enabled": true, "answers": true,
		"steps": []any{map[string]any{"id": "one", "action": "tag.create", "args": map[string]any{"name": "old"}}}}); err != nil {
		t.Fatal(err)
	}
	res, err := disp.Execute(t.Context(), "old.star", nil)
	if _, answered := res.Answer(); err != nil || answered || res.Data == nil {
		t.Fatalf("answered %v, data %v, %v", answered, res.Data, err)
	}
}
