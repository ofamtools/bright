package runlayer

import "testing"

func TestAnEmptyContentListIsDataUnlessAToolAnswered(t *testing.T) {
	a := readAnswer(map[string]any{"content": []any{
		map[string]any{"type": "text", "text": `{"content": [], "messages": [{"id": "1"}]}`},
	}})
	if len(a.Items) != 1 {
		t.Fatalf("the messages next to an empty content list are kept: %+v", a)
	}
	if a = readAnswer(map[string]any{"content": []any{}, "isError": true}); !a.Failed {
		t.Fatalf("a tool that failed without a text still failed: %+v", a)
	}
}
