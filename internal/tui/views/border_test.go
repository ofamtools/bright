package views

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// A view gets presenters. No record, no source of records and no store can be reached from there.
func TestAViewCannotReachARecord(t *testing.T) {
	seen := map[reflect.Type]bool{}
	var walk func(x reflect.Type, path string)
	walk = func(x reflect.Type, path string) {
		if seen[x] {
			return
		}
		seen[x] = true
		if slices.Contains([]string{"Record", "RecordList", "Dataset", "Store", "AppState"}, x.Name()) {
			t.Errorf("%s is a %v", path, x)
		}
		switch x.Kind() {
		case reflect.Map:
			walk(x.Key(), path+"[key]")
			walk(x.Elem(), path+"[]")
		case reflect.Slice, reflect.Pointer, reflect.Array, reflect.Chan:
			walk(x.Elem(), path+"[]")
		case reflect.Struct:
			for i := range x.NumField() {
				walk(x.Field(i).Type, path+"."+x.Field(i).Name)
			}
		case reflect.Func:
			for i := range x.NumIn() {
				walk(x.In(i), path+"(in)")
			}
			for i := range x.NumOut() {
				walk(x.Out(i), path+"(out)")
			}
		case reflect.Interface:
			for i := range x.NumMethod() {
				walk(x.Method(i).Type, path+"."+x.Method(i).Name)
			}
		}
	}
	walk(reflect.TypeFor[BindInput](), "BindInput")
	if len(seen) < 25 {
		t.Errorf("the walk saw only %d types", len(seen))
	}
}

func TestViewsHasSevenMethods(t *testing.T) {
	if n := reflect.TypeFor[Views]().NumMethod(); n != 7 {
		t.Errorf("Views has %d methods, want 7", n)
	}
}

// The engine knows nothing of Bright. Only package fb may use internal/render.
func TestTheEngineImportsNothingOfBright(t *testing.T) {
	files := 0
	for _, dir := range []string{"value", "presenter", "views", "renderer"} {
		names, err := filepath.Glob(filepath.Join("..", dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range names {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			files++
			src, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			file, err := parser.ParseFile(token.NewFileSet(), name, src, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			for _, imp := range file.Imports {
				path, _ := strconv.Unquote(imp.Path.Value)
				bright := strings.HasPrefix(path, "bright/") && !strings.HasPrefix(path, "bright/internal/tui/")
				if bright || path == "bright/internal/tui/fb" || path == "os" || path == "net" || strings.HasPrefix(path, "net/") || strings.HasPrefix(path, "os/") || strings.Contains(path, "sql") {
					t.Errorf("%s imports %s", name, path)
				}
			}
			if text := string(src); strings.Contains(text, "map[string]any") || strings.Contains(text, "interface{}") {
				t.Errorf("%s has a value without a type", name)
			}
		}
	}
	if files < 15 {
		t.Errorf("only %d files were read", files)
	}
}
