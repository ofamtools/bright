package archtest

import (
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
)

// Which pipelines, steps and queues there are is data, and the owner can change all of it. So no
// Go code names one of them. The code of pipelines and queues also knows nothing of what they are
// used for here, and nothing of any repo.
func TestNoCodeNamesAPipeline(t *testing.T) {
	root := filepath.Join("..", "..")
	names := pipelineNames(t, root)
	if len(names) < 10 {
		t.Fatalf("only %d names were read from the data, so this checks nothing", len(names))
	}
	scripts := scriptNames(t, root)
	titles := map[string]bool{} // a step may be called after the action that it runs
	for _, a := range catalog.BuiltinActions() {
		titles[a.Title], titles[a.ShortLabel] = true, true
	}
	seen := 0
	for _, dir := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(file string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
				return err
			}
			rel, err := filepath.Rel(root, file)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			hits, err := nameHits(file, nil, codeOf(rel), names, scripts, titles)
			for _, hit := range hits {
				t.Errorf("%s:%s", rel, hit)
			}
			seen++
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if seen < 100 {
		t.Fatalf("only %d files were read", seen)
	}
}

// The check finds what it is there for, and leaves alone what only looks like it.
func TestTheNameCheckFindsNames(t *testing.T) {
	names, scripts := []string{"wash-cold", "Hang It Up", "dry"}, []string{"scripts/iron.sh"}
	titles := map[string]bool{"Hang It Up now": true}
	for src, want := range map[string]int{
		`var a = "wash-cold"`:                   1,
		`var a = "then Hang It Up."`:            1,
		`var a = "Hang It Up now"`:              0, // the title of an action
		`var a = "prewash-colder"`:              0,
		`var a = "dry"`:                         1,
		`var a = "dry run"`:                     0, // a name of one word is an ordinary word too
		`func f() { reviewDone() }`:             1,
		`var preview, assigned = "sign", 0`:     1,
		`var a = "bash scripts/iron.sh"`:        1,
		`var a = "github.com/ofamtools/bright"`: 1,
		"// the review\nvar a = 1":              0,
	} {
		hits, err := nameHits("x.go", "package x\n"+src, engineCode, names, scripts, titles)
		if err != nil || len(hits) != want {
			t.Errorf("%s: %v %v, want %d", src, hits, err, want)
		}
	}
	if hits, _ := nameHits("x.go", "package x\nvar a, review = \"dry\", \"wash-cold\"", otherCode, names, scripts, titles); len(hits) != 1 {
		t.Errorf("outside the code of pipelines only the name counts: %v", hits)
	}
}

type codeKind int

const (
	otherCode codeKind = iota
	engineCode
	pageCode // as engineCode, but a sign is a mark on the screen there
)

func codeOf(rel string) codeKind {
	dir, base := path.Dir(rel), path.Base(rel)
	switch {
	case dir == "internal/pipeline", dir == "internal/queue":
		return engineCode
	case dir == "internal/page/pipelines", dir == "internal/page/runs", dir == "internal/page/queues":
		return pageCode
	case slices.Contains([]string{"step_fields.go", "run_params.go", "answer_params.go"}, base):
		return engineCode
	case slices.Contains([]string{"internal/catalog", "internal/daemon", "internal/dispatch", "internal/domain", "internal/store"}, dir) &&
		(strings.Contains(base, "pipeline") || strings.Contains(base, "queue")):
		return engineCode
	}
	return otherCode
}

// useWords are what the pipelines of this repo are for.
var useWords = regexp.MustCompile(`^(releas(e|es|ed|ing)|review(s|er|ers|ed|ing)?|install(s|ed|er|ing)?|sign(s|ed|ing|ature)?|codesign|changelog)$`)

var wordPattern = regexp.MustCompile(`[A-Z]+(?:[a-z]+)?|[a-z]+`)

func nameHits(file string, src any, code codeKind, names, scripts []string, titles map[string]bool) ([]string, error) {
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, file, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var hits []string
	hit := func(pos token.Pos, format string, args ...any) {
		hits = append(hits, fmt.Sprintf("%d: ", fset.Position(pos).Line)+fmt.Sprintf(format, args...))
	}
	words := func(pos token.Pos, text string) {
		for _, word := range wordPattern.FindAllString(text, -1) {
			word = strings.ToLower(word)
			if useWords.MatchString(word) && (code != pageCode || word != "sign") {
				hit(pos, "%q says %s: what a pipeline is for stands in its data", text, word)
			}
		}
	}
	ast.Inspect(parsed, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.ImportSpec:
			return false
		case *ast.Ident:
			if code != otherCode {
				words(n.Pos(), n.Name)
			}
		case *ast.BasicLit:
			if n.Kind != token.STRING {
				return true
			}
			text, err := strconv.Unquote(n.Value)
			if err != nil || titles[text] {
				return true
			}
			for _, name := range names {
				oneWord := !strings.ContainsAny(name, " -_.")
				if oneWord && code != otherCode && text == name || !oneWord && containsWhole(text, name) {
					hit(n.Pos(), "%q names %q, which is data", text, name)
				}
			}
			if code == otherCode {
				return true
			}
			words(n.Pos(), text)
			for _, script := range append([]string{"ofamtools"}, scripts...) {
				if strings.Contains(text, script) {
					hit(n.Pos(), "%q names %s, which belongs to one repo", text, script)
				}
			}
		}
		return true
	})
	return hits, nil
}

// containsWhole reports whether name is in text and does not go on as a longer word.
func containsWhole(text, name string) bool {
	inWord := func(b byte) bool {
		return b == '-' || b == '_' || '0' <= b && b <= '9' || 'a' <= b && b <= 'z' || 'A' <= b && b <= 'Z'
	}
	for from := 0; ; {
		i := strings.Index(text[from:], name)
		if i < 0 {
			return false
		}
		i += from
		end := i + len(name)
		if (i == 0 || !inWord(text[i-1])) && (end == len(text) || !inWord(text[end])) {
			return true
		}
		from = i + 1
	}
}

// pipelineNames are the IDs and names of all pipelines, steps and queues that Mabuchii brings, and
// of those in the files of this repo.
func pipelineNames(t *testing.T, root string) []string {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(root, "internal", "store", "*pipelines.json"))
	if len(files) == 0 {
		t.Fatal("the pipelines that come with Mabuchii are not where this looks for them")
	}
	ours, _ := filepath.Glob(filepath.Join(root, "scripts", "release", "*.json"))
	names := map[string]bool{}
	for _, file := range append(files, ours...) {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		type entry struct {
			ID    string  `json:"id"`
			Title string  `json:"title"`
			Name  string  `json:"name"`
			Steps []entry `json:"steps"`
		}
		var data struct{ Pipelines, Steps, Queues []entry }
		if err := json.Unmarshal(raw, &data); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		all := slices.Concat(data.Pipelines, data.Steps, data.Queues)
		for _, one := range data.Pipelines {
			all = append(all, one.Steps...)
		}
		for _, one := range all {
			for _, name := range []string{one.ID, one.Title, one.Name} {
				if name != "" {
					names[name] = true
				}
			}
		}
	}
	return slices.Sorted(maps.Keys(names))
}

func scriptNames(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(filepath.Join(root, "scripts"), func(file string, d fs.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(file, ".sh") {
			out = append(out, d.Name())
		}
		return err
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return out
}
