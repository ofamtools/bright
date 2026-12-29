package ruleform

import (
	"reflect"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestRulesAreBuiltFromChoices(t *testing.T) {
	props := []domain.PropertySpec{
		{Name: "harness", Type: domain.PropRef, TargetKind: "harness"},
		{Name: "mode", Label: "Mode", Type: domain.PropEnum, Options: []string{"plan", "auto"}},
		{Name: "done", Type: domain.PropBool},
	}
	stored := []any{map[string]any{"harness": map[string]any{"not": "shell"}}}
	e := New("effort", props, stored)
	if f := e.Fields(0, "harness"); f[0].Value != isNot || f[1].Type != domain.PropRef || f[1].TargetKind != "harness" || f[1].Value != "shell" {
		t.Errorf("the inputs of a stored condition are %+v", f)
	}
	if f := e.Fields(1, "mode"); f[1].Type != domain.PropEnum || len(f[1].Options) != 2 {
		t.Errorf("a choice is not chosen from its options: %+v", f)
	}
	if f := e.Fields(1, "done"); f[1].Type != domain.PropBool {
		t.Errorf("a switch is not a switch: %+v", f)
	}
	e.Set(1, "mode", map[string]any{"how": is, "value": "plan"})
	e.Set(1, "done", map[string]any{"how": is, "value": true})
	want := []any{stored[0], map[string]any{"mode": "plan", "done": true}}
	if got := e.Value(); !reflect.DeepEqual(got, want) {
		t.Errorf("the rules are %v, want %v", got, want)
	}
	if got := Words(props, e.Value()); got != "harness is not shell or done is true and Mode is plan" {
		t.Errorf("in words: %q", got)
	}
	e.Drop(0, "harness")
	if got := e.Value(); len(got) != 1 || len(stored) != 1 {
		t.Errorf("a group without conditions stays: %v", got)
	}
}
