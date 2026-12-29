package domain

import "testing"

func TestTriesOfReleases(t *testing.T) {
	type part struct {
		run string
		try int
	}
	for name, c := range map[string]struct {
		parts []part
		made  map[string]int
		want  int
	}{
		"a retry that no part names":         {[]part{{"a", 1}}, map[string]int{"a": 2}, 2},
		"a retry that is written already":    {[]part{{"a", 2}}, map[string]int{"a": 2}, 2},
		"both tries have parts":              {[]part{{"a", 1}, {"a", 2}}, map[string]int{"a": 2}, 2},
		"a run before it with a retry":       {[]part{{"a", 1}, {"b", 3}}, map[string]int{"a": 2, "b": 1}, 3},
		"parts without a run are of the run": {[]part{{"a", 0}, {"", 1}, {"", 2}}, nil, 2},
		"a part without a run is before it":  {[]part{{"", 1}, {"b", 2}}, map[string]int{"b": 2}, 3},
	} {
		var tally TryTally
		for _, p := range c.parts {
			tally.Add(p.run, p.try)
		}
		if got := tally.Total(func(run string) int { return c.made[run] }); got != c.want {
			t.Errorf("%s: %d tries, want %d", name, got, c.want)
		}
	}
}
