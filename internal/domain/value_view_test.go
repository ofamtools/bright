package domain

import (
	"slices"
	"testing"
)

func TestValueViewSaysWhatASettingCanBe(t *testing.T) {
	view := func(now, def any, props map[string]any) ValueView {
		return ViewValue(ValueSpec(Record{Kind: "setting", ID: "x", Props: props}, PropertySpec{Name: "value"}), now, def)
	}
	bool_ := view(false, true, map[string]any{"valueType": "bool"})
	if bool_.Kind != ValueChoice || bool_.Now != "off" || !bool_.Changed() || !slices.Equal(bool_.Choices, []string{"on", "off"}) {
		t.Fatalf("bool: %+v", bool_)
	}
	enum := view("dark", "auto", map[string]any{"valueType": "enum", "options": []any{"auto", "dark"}})
	if enum.Kind != ValueChoice || enum.At() != 1 || enum.Default != "auto" {
		t.Fatalf("enum: %+v", enum)
	}
	list := view("a,b", "", map[string]any{"valueType": "string", "listOf": "noun"})
	if list.Kind != ValueSeveral || list.Word != "noun" || !slices.Equal(list.Picked, []string{"a", "b"}) {
		t.Fatalf("list: %+v", list)
	}
	if got := MergeList([]string{"b", "a", "c"}, []string{"c", "d", "b"}); !slices.Equal(got, []string{"b", "c", "d"}) {
		t.Fatalf("picking again keeps the order: %v", got)
	}
	for word, props := range map[string]map[string]any{
		"number 1–24, rows": {"valueType": "int", "min": float64(1), "max": float64(24), "unit": "rows"}, // as read from the store
		"theme":             {"valueType": "ref", "targetKind": "theme"},
		"model":             {"valueType": "string", "valueOf": "model", "suggestions": []any{"haiku"}},
		"text":              {"valueType": "string"},
		"file":              {"valueType": "path"},
	} {
		if v := view("5", nil, props); v.Word != word || v.HasDefault {
			t.Errorf("want the word %q: %+v", word, v)
		}
	}
}

func TestCompareBuiltinsFindsWhatIsNewChangedAndGone(t *testing.T) {
	before := Builtins{Version: "v1.0.0",
		Keys:     []Builtin{{ID: "a", Key: "g a"}, {ID: "b", Key: "b", When: "x"}, {ID: "same", Key: "s"}},
		Settings: []Builtin{{ID: "n", Value: float64(3)}, {ID: "t", Value: "on"}},
		Actions:  []Builtin{{ID: "act", Title: "Old title"}},
	}
	after := Builtins{Version: "v1.0.1",
		Keys:     []Builtin{{ID: "a", Key: "g A"}, {ID: "c", Key: "c"}, {ID: "same", Key: "s", Title: "other words"}},
		Settings: []Builtin{{ID: "n", Value: 3}, {ID: "t", Value: "off"}},
		Actions:  []Builtin{{ID: "act", Title: "New title"}},
	}
	rel := CompareBuiltins(before, after)
	var got []string
	for _, it := range append(rel.Keys, rel.Settings...) {
		got = append(got, it.What+" "+it.Now.ID)
	}
	if want := []string{"new c", "changed a", "removed b", "changed t"}; !slices.Equal(got, want) || len(rel.Actions) != 0 || rel.Keys[1].Was.Key != "g a" {
		t.Fatalf("got %v, want %v; %d actions", got, want, len(rel.Actions))
	}
}
