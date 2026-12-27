package domain

import "testing"

func TestANounSaysIfItIsADotAndWhereALinkGoes(t *testing.T) {
	for _, c := range []struct {
		says       string
		still, now bool // while it does not run, and while it does
	}{{"", true, true}, {"always", true, true}, {"live", false, true}, {"never", false, false}, {"false", false, false}} {
		n := Record{Kind: "noun", ID: "pane", Props: map[string]any{ShowInDotBarProp: c.says}}.NounSchema()
		if n.InDotBar(false) != c.still || n.InDotBar(true) != c.now {
			t.Errorf("%q: still %v, running %v", c.says, n.InDotBar(false), n.InDotBar(true))
		}
	}
	noun := Record{Kind: "noun", ID: "question", Props: map[string]any{ShowPageProp: "decisions", ShowPagesProp: map[string]any{"data": "show"}}}
	if noun.ShowPage("tasks") != "decisions" || noun.ShowPage("data:tree", "data") != HomeShow || (Record{}).ShowPage() != HomeShow {
		t.Errorf("show pages: %q %q", noun.ShowPage("tasks"), noun.ShowPage("data:tree", "data"))
	}
	if NextTemplate(TemplateStack) != TemplateNav || NextTemplate(TemplateNav) != TemplateStack || (Record{}).Template() != TemplateStack {
		t.Error("templates must cycle, and stack is the default")
	}
}
