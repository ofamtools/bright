package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode"
)

const (
	deterministicDebtFile   = "deterministic_debt.json"
	pagesPipeDataCfgPath    = "internal/app/pages_pipe_data_cfg.go"
	pagesPipeDataCfgLineCap = 650
)

type deterministicDebt struct {
	Note            string   `json:"note"`
	DomainFilenames []string `json:"domainFilenames"`
	LegacyRenderers []string `json:"legacyRenderers"`
}

func readDeterministicDebt(t *testing.T) deterministicDebt {
	t.Helper()
	var out deterministicDebt
	readStrict(t, deterministicDebtFile, &out)
	return out
}

// TestDomainFilenames bans wave*.go, sprint*.go, phase*.go, milestone*.go, and bespoke
// *_modal.go wrappers across internal/ with a zero-slack allowlist for historical files.
func TestDomainFilenames(t *testing.T) {
	root := filepath.Join("..", "..")
	debt := readDeterministicDebt(t)
	allowed := map[string]bool{}
	for _, rel := range debt.DomainFilenames {
		allowed[rel] = true
	}
	seenAllowed := map[string]bool{}

	err := filepath.WalkDir(filepath.Join(root, "internal"), func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); strings.HasPrefix(name, ".") || name == "vendor" || name == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(file, ".go") {
			return nil
		}
		rel, err := filepath.Rel(root, file)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		base := strings.ToLower(path.Base(rel))
		if !isBannedDomainFilename(base) {
			return nil
		}
		if allowed[rel] {
			seenAllowed[rel] = true
			return nil
		}
		t.Errorf("%s uses a banned filename (no wave*/sprint*/phase*/milestone* or bespoke *_modal.go files; name files after their domain module)", rel)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range debt.DomainFilenames {
		if !seenAllowed[rel] {
			t.Errorf("stale domainFilenames entry %q in %s — remove it now that the file is gone", rel, deterministicDebtFile)
		}
	}
}

func isBannedDomainFilename(base string) bool {
	for _, prefix := range []string{"wave", "sprint", "phase", "milestone"} {
		if strings.HasPrefix(base, prefix) {
			return true
		}
	}
	return strings.HasSuffix(base, "_modal.go")
}

// TestNoLegacyNamedRenderers flags *Legacy*, *Old*, and *V2* Draw/Render functions
// under internal/page/ and internal/render/ so parallel legacy renderers never creep in.
func TestNoLegacyNamedRenderers(t *testing.T) {
	root := filepath.Join("..", "..")
	debt := readDeterministicDebt(t)
	allowed := map[string]bool{}
	for _, entry := range debt.LegacyRenderers {
		allowed[entry] = true
	}
	seenAllowed := map[string]bool{}

	for _, dir := range []string{"internal/page", "internal/render"} {
		err := filepath.WalkDir(filepath.Join(root, filepath.FromSlash(dir)), func(file string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if name := d.Name(); strings.HasPrefix(name, ".") || name == "vendor" || name == "testdata" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
				return nil
			}
			rel, err := filepath.Rel(root, file)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			for _, decl := range parsed.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Name == nil {
					continue
				}
				if !isLegacyRendererName(fn.Name.Name) {
					continue
				}
				key := rel + ":" + fn.Name.Name
				if allowed[key] {
					seenAllowed[key] = true
					continue
				}
				t.Errorf("%s defines legacy/parallel renderer function %q (keep one renderer per surface; see AGENTS.md)", rel, fn.Name.Name)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, entry := range debt.LegacyRenderers {
		if !seenAllowed[entry] {
			t.Errorf("stale legacyRenderers entry %q in %s — remove it now that the function is gone", entry, deterministicDebtFile)
		}
	}
}

func isLegacyRendererName(name string) bool {
	tokens := splitIdentWords(name)
	hasSurface := slices.ContainsFunc(tokens, func(w string) bool {
		return w == "draw" || w == "render" || w == "renderer"
	})
	if !hasSurface {
		return false
	}
	return slices.ContainsFunc(tokens, func(w string) bool {
		return w == "legacy" || w == "old" || w == "v2"
	})
}

func splitIdentWords(ident string) []string {
	var words []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			words = append(words, strings.ToLower(string(cur)))
			cur = cur[:0]
		}
	}
	runes := []rune(ident)
	for i, r := range runes {
		if r == '_' {
			flush()
			continue
		}
		if i > 0 && unicode.IsUpper(r) && len(cur) > 0 {
			prev := runes[i-1]
			nextLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
			if unicode.IsLower(prev) || unicode.IsDigit(prev) || (unicode.IsUpper(prev) && nextLower) {
				flush()
			}
		}
		cur = append(cur, r)
	}
	flush()
	return words
}

// TestPagesPipeDataCfgSizeCap enforces the documented < 650-line cap on
// internal/app/pages_pipe_data_cfg.go.
func TestPagesPipeDataCfgSizeCap(t *testing.T) {
	full := filepath.Join("..", "..", filepath.FromSlash(pagesPipeDataCfgPath))
	src, err := os.ReadFile(full)
	if err != nil {
		t.Fatalf("read %s: %v", pagesPipeDataCfgPath, err)
	}
	if got := lineCount(src); got >= pagesPipeDataCfgLineCap {
		t.Errorf("%s has %d lines, must be strictly under %d lines (see AGENTS.md)", pagesPipeDataCfgPath, got, pagesPipeDataCfgLineCap)
	}
}
