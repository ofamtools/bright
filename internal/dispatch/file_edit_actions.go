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

	"bright/internal/domain"
	"bright/internal/structdoc"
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
	text, err := os.ReadFile(path)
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

// textArg is a text as it was given, with the spaces and line ends around it.
func textArg(args map[string]any, key string) string {
	if v := args[key]; v != nil {
		return domain.FormatValue(v)
	}
	return ""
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
	old, mode, err := readOld(path)
	if err != nil {
		return Result{}, err
	}
	if expect := strArg(args, "expect"); expect != "" && expect != stampOf(old) {
		return Result{}, fmt.Errorf("%s: %w", path, domain.ErrFileChanged)
	}
	return putText(ctx, actionID, path, old, []byte(textArg(args, "text")), mode)
}

func setFileValue(ctx context.Context, actionID, path string, args map[string]any) (Result, error) {
	old, mode, err := readOld(path)
	if err != nil {
		return Result{}, err
	}
	if old == nil {
		return Result{}, fmt.Errorf("there is no file %s", path)
	}
	text, at := string(old), strArg(args, "at")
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
	change, err := doc.Set(found[0], structdoc.Literal(textArg(args, "value")))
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
	old, err := os.ReadFile(path)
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
