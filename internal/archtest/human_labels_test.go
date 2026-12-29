package archtest

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
)

// Contract for AC-7: static gates that keep raw syntax and unannotated references out.
// (Schema label coverage lives in internal/store/labels_test.go.)

// refParam reads the annotations through the ParamSpec JSON contract.
type refParam struct {
	Name           string `json:"name"`
	Type           string `json:"type"`
	TargetKind     string `json:"targetKind"`
	TargetKindFrom string `json:"targetKindFrom"`
}

func TestReferenceParamsDeclareTheirTarget(t *testing.T) {
	refNames := map[string]bool{
		"id": true, "taskId": true, "parentId": true, "pipelineId": true,
		"paneId": true, "runId": true, "fromId": true, "toId": true,
	}
	want := map[string]refParam{
		"task.create.parentId":         {TargetKind: "task"},
		"task.run_pipeline.pipelineId": {TargetKind: "pipeline"},
		"pane.assign_task.id":          {TargetKind: "pane"},
		"pane.spawn.harness":           {TargetKind: "harness"},
		"agent.event.pane":             {TargetKind: "pane"},
		"pipeline.status.runId":        {TargetKind: "run"},
		"slack.reply.id":               {TargetKind: "slack_message"},
		"step.move.id":                 {TargetKind: "step"},
		"ui.minor_mode.toggle.mode":    {TargetKind: "mode"},
		"record.list.kind":             {TargetKind: "noun"},
		"record.set.kind":              {TargetKind: "noun"},
		"record.set.id":                {TargetKindFrom: "kind"},
		"relation.list.id":             {TargetKindFrom: "kind"},
		"relation.add.fromId":          {TargetKindFrom: "fromKind"},
		"relation.add.toId":            {TargetKindFrom: "toKind"},
	}
	for _, spec := range catalog.NewDefault().All() {
		raw, err := json.Marshal(spec.Params)
		if err != nil {
			t.Fatal(err)
		}
		var params []refParam
		if err := json.Unmarshal(raw, &params); err != nil {
			t.Fatal(err)
		}
		siblings := map[string]bool{}
		for _, p := range params {
			siblings[p.Name] = true
		}
		for _, p := range params {
			key := spec.ID + "." + p.Name
			// The one non-reference: a new record's optional explicit ID.
			if refNames[p.Name] && key != "record.create.id" {
				if p.Type != "ref" || (p.TargetKind == "") == (p.TargetKindFrom == "") {
					t.Errorf("%s must be a ref with exactly one of targetKind/targetKindFrom, got %+v", key, p)
				}
			}
			if p.TargetKindFrom != "" && !siblings[p.TargetKindFrom] {
				t.Errorf("%s takes its kind from unknown param %q", key, p.TargetKindFrom)
			}
			if w, ok := want[key]; ok {
				if p.Type != "ref" || p.TargetKind != w.TargetKind || p.TargetKindFrom != w.TargetKindFrom {
					t.Errorf("%s = %+v, want ref to %+v", key, p, w)
				}
				delete(want, key)
			}
		}
	}
	for key := range want {
		t.Errorf("catalog param %s not found", key)
	}
}

func TestNoRawSyntaxPromptsInApp(t *testing.T) {
	banned := regexp.MustCompile(`(?i)format:|key\s*=\s*value|json|\bIDs?\b`)
	files, err := filepath.Glob(filepath.Join("..", "app", "*.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("glob app sources: %v (%d files)", err, len(files))
	}
	fset := token.NewFileSet()
	calls := 0
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "openInputDialog" || len(call.Args) < 2 {
				return true
			}
			calls++
			for _, arg := range call.Args[:2] { // title and hint
				ast.Inspect(arg, func(n ast.Node) bool {
					switch x := n.(type) {
					case *ast.BasicLit:
						if s, err := strconv.Unquote(x.Value); err == nil && banned.MatchString(s) {
							t.Errorf("%s: prompt asks for raw syntax: %q", fset.Position(x.Pos()), s)
						}
					case *ast.SelectorExpr:
						if x.Sel.Name == "ID" {
							t.Errorf("%s: prompt shows a raw record ID", fset.Position(x.Pos()))
						}
					}
					return true
				})
			}
			return true
		})
	}
	if calls == 0 {
		t.Fatal("no openInputDialog calls found: the audit no longer checks anything")
	}
}
