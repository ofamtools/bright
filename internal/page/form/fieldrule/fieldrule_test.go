package fieldrule

import "testing"

func TestVisibleWhenOneGroupFits(t *testing.T) {
	not := func(v any) map[string]any { return map[string]any{Not: v} }
	dnf := []map[string]any{{"a": "x"}, {"b": 2, "c": true}}
	for name, tc := range map[string]struct {
		rules  []map[string]any
		values map[string]any
		want   bool
	}{
		"no rules":              {nil, nil, true},
		"the first group":       {dnf, map[string]any{"a": "x"}, true},
		"the whole second one":  {dnf, map[string]any{"b": "2", "c": "true"}, true},
		"half of the second":    {dnf, map[string]any{"b": float64(2)}, false},
		"nothing":               {dnf, map[string]any{"a": "y"}, false},
		"a switch never set":    {[]map[string]any{{"done": false}}, nil, true},
		"any other value":       {[]map[string]any{{"a": not("x")}}, map[string]any{"a": "y"}, true},
		"not any other value":   {[]map[string]any{{"a": not("x")}}, map[string]any{"a": "x"}, false},
		"any other than unset":  {[]map[string]any{{"a": not("x")}}, nil, true},
		"one of several values": {[]map[string]any{{"tags": "ui"}}, map[string]any{"tags": []any{"api", "ui"}}, true},
		"empty":                 {[]map[string]any{{"a": ""}}, map[string]any{"a": []any{}}, true},
	} {
		if got := Visible(tc.rules, tc.values); got != tc.want {
			t.Errorf("%s: visible = %v, want %v", name, got, tc.want)
		}
	}
}
