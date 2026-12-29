package dispatch

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/o-edit/structdoc"
)

type textWritten struct {
	Path  string `json:"path"`
	Stamp string `json:"stamp"` // the SHA-256 of the text, for the next expect
}

type fileValue struct {
	Path  string `json:"path"`
	Kind  string `json:"kind"`
	Value string `json:"value"` // as it stands in the file
}

func (d *Dispatcher) dispatchFileEdit(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	path, _, err := d.resolveFSPath(ctx, "file", args)
	if err != nil {
		return Result{}, err
	}
	if actionID == "file.edit" {
		return Result{
			ActionID: actionID, Message: "Editor: " + filepath.Base(path), Done: path,
			UIEffect: "file.edit", Meta: map[string]any{"path": path},
		}, nil
	}
	text, err := readRegular(path)
	if err != nil {
		return Result{}, err
	}
	doc, err := parseJSONFile(path, string(text))
	if err != nil {
		return Result{}, err
	}
	found, err := doc.Query(strArg(args, "at"))
	if err != nil {
		return Result{}, err
	}
	out := make([]fileValue, len(found))
	for i, n := range found {
		out[i] = fileValue{Path: n.Path(), Kind: string(n.Kind()), Value: doc.Raw(n)}
	}
	return Result{ActionID: actionID, Message: fmt.Sprintf("%d values in %s", len(out), path), Done: out}, nil
}

// textArg is a text as it was given, with the spaces and line ends around it. An empty text is
// one too, but none at all is a mistake that would empty what is there.
func textArg(args map[string]any, key string) (string, error) {
	if v := args[key]; v != nil {
		return domain.FormatValue(v), nil
	}
	return "", fmt.Errorf("%s is missing. Give \"\" for an empty one", key)
}

// readRegular reads a file, and nothing that could make it wait, such as a pipe.
func readRegular(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is no regular file", path)
	}
	return os.ReadFile(path)
}

func parseJSONFile(path, text string) (*structdoc.JSON, error) {
	doc, err := structdoc.ParseJSON(text, structdoc.HasLines(path))
	var bad *structdoc.SyntaxError
	if errors.As(err, &bad) {
		line := 1 + strings.Count(text[:bad.Offset], "\n")
		return nil, fmt.Errorf("%s is no JSON: line %d: %w", path, line, err)
	}
	return doc, err
}

// writeText runs with the lock of the folder.
func writeText(ctx context.Context, actionID, path string, args map[string]any) (Result, error) {
	text, err := textArg(args, "text")
	if err != nil {
		return Result{}, err
	}
	old, mode, err := readOld(path)
	if err != nil {
		return Result{}, err
	}
	if expect := strArg(args, "expect"); expect != "" && expect != stampOf(old) {
		return Result{}, fmt.Errorf("%s: %w", path, domain.ErrFileChanged)
	}
	return putText(ctx, actionID, path, old, []byte(text), mode)
}

func setFileValue(ctx context.Context, actionID, path string, args map[string]any) (Result, error) {
	value, err := textArg(args, "value")
	if err != nil {
		return Result{}, err
	}
	at := strArg(args, "at")
	if at == "" || strings.HasSuffix(at, ".") { // a query would take these for what stands before
		return Result{}, fmt.Errorf("at %q names no value. The whole file is $", at)
	}
	old, mode, err := readOld(path)
	if err != nil {
		return Result{}, err
	}
	if old == nil {
		return Result{}, fmt.Errorf("there is no file %s", path)
	}
	text := string(old)
	doc, err := parseJSONFile(path, text)
	if err != nil {
		return Result{}, err
	}
	found, err := doc.Query(at)
	if err != nil {
		return Result{}, err
	}
	if len(found) != 1 {
		return Result{}, fmt.Errorf("%s has %d values at %s, and one is needed", path, len(found), at)
	}
	change, err := doc.Set(found[0], structdoc.Literal(value))
	if err != nil {
		return Result{}, err
	}
	return putText(ctx, actionID, path, old, []byte(structdoc.Apply(text, change)), mode)
}

// readOld is nil for a file that is not there.
func readOld(path string) ([]byte, fs.FileMode, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0o644, nil
	}
	if err != nil {
		return nil, 0, err
	}
	old, err := readRegular(path)
	if old == nil {
		old = []byte{}
	}
	return old, info.Mode().Perm(), err
}

func stampOf(old []byte) string {
	if old == nil {
		return "none"
	}
	return domain.TextStamp(old)
}

func putText(ctx context.Context, actionID, path string, old, text []byte, mode fs.FileMode) (Result, error) {
	done := Result{ActionID: actionID, Message: "Saved " + path, Done: textWritten{Path: path, Stamp: domain.TextStamp(text)}}
	if old != nil && bytes.Equal(old, text) {
		done.Message = path + " has that text already"
		return done, nil
	}
	fresh, err := writeBeside(path, bytes.NewReader(text), mode)
	if err != nil {
		return Result{}, err
	}
	defer os.Remove(fresh) // after the move there is nothing left of it
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	return done, moveIn(fresh, path)
}
