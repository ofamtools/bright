package dispatch

import (
	"reflect"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
)

func TestPipelineRunTakesValues(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.Create(t.Context(), "pipeline", "p", map[string]any{"title": "Laundry"}); err != nil {
		t.Fatal(err)
	}
	d := New(st, catalog.NewDefault(), nil, pipeline.NewEngine(st, nil, nil))
	res, err := d.Execute(t.Context(), "pipeline.run", map[string]any{"id": "p", "values": `{"file": "a.txt"}`})
	if err != nil {
		t.Fatal(err)
	}
	if run, _ := res.Data.(domain.Record); run.StringProp("status") != "passed" || !reflect.DeepEqual(run.Props["values"], map[string]any{"file": "a.txt"}) {
		t.Errorf("the run is %v", res.Data)
	}
	for _, wrong := range []any{`{"file": `, "a.txt", `["a"]`} {
		if _, err := d.Execute(t.Context(), "pipeline.run", map[string]any{"id": "p", "values": wrong}); err == nil || !strings.Contains(err.Error(), "has to be a JSON object") {
			t.Errorf("%v: %v", wrong, err)
		}
	}
}
