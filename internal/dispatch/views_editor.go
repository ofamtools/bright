package dispatch

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/view"
	"golang.org/x/term"
)

// exportView is a view as JSON that applyView reads. The mark says which state it was made
// from.
func exportView(rec domain.Record) string {
	out := map[string]any{"id": rec.ID, "mark": catalog.ViewMark(rec.Props)}
	for _, k := range viewContent {
		out[k] = rec.Props[k]
	}
	if l, err := view.ReadLayout(rec.Props["layout"]); err == nil {
		out["layout"] = l.JSON()
	}
	return view.Format(out)
}

func (d *Dispatcher) applyView(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	content := args["content"]
	if path := strArg(args, "file"); path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			return Result{}, err
		}
		content = string(raw)
	}
	if content == nil {
		return Result{}, errors.New("give the JSON of a view with --file PATH, or --content - to read it from standard input. bright view export prints one")
	}
	rec, err := d.applyJSON(ctx, content, strArg(args, "view"))
	if err != nil {
		return Result{}, err
	}
	res := Result{ActionID: actionID, Message: "Saved " + rec.Ref().String(), Done: rec}
	if lib, err := d.viewLibrary(ctx); err == nil {
		res.Warnings = view.Check(rec, lib).NotesOn(view.Whole)
	}
	return res, nil
}

// applyJSON saves a view from what exportView wrote.
func (d *Dispatcher) applyJSON(ctx context.Context, content any, id string) (domain.Record, error) {
	props, _ := content.(map[string]any)
	if text, ok := content.(string); ok {
		if err := json.Unmarshal([]byte(text), &props); err != nil {
			return domain.Record{}, fmt.Errorf("this is not the JSON of a view: %w", jsonPlace(text, err))
		}
	}
	id = cmp.Or(id, domain.FormatValue(props["id"]))
	if id == "" {
		return domain.Record{}, errors.New(`the JSON has no "id": which view is it?`)
	}
	patch := map[string]any{}
	for k, v := range props {
		switch {
		case slices.Contains(viewContent, k):
			patch[k] = v
		case k != "id" && k != "mark":
			return domain.Record{}, fmt.Errorf("a view has no %q. Possible: id, %s", k, strings.Join(viewContent, ", "))
		}
	}
	if patch["layout"] == nil {
		return domain.Record{}, errors.New(`the JSON has no "layout"`)
	}
	rec, err := d.store.Get(ctx, domain.Ref{Kind: "view", ID: id})
	if errors.Is(err, store.ErrNotFound) {
		return d.store.Create(ctx, "view", id, patch)
	}
	if err != nil {
		return domain.Record{}, err
	}
	saved, err := d.saveView(ctx, rec, domain.FormatValue(props["mark"]), patch)
	if errors.Is(err, errViewChanged) {
		err = fmt.Errorf("%s: %w. bright view export %s prints it as it is now. To overwrite it anyway, take \"mark\" out of the JSON", id, err, id)
	}
	return saved, err
}

// jsonPlace adds the line to an error about a text of JSON.
func jsonPlace(text string, err error) error {
	var bad *json.SyntaxError
	if !errors.As(err, &bad) {
		return err
	}
	return fmt.Errorf("line %d: %w", 1+strings.Count(text[:min(int(bad.Offset), len(text))], "\n"), err)
}

// editInTerminal opens a view in the owner's editor, when there is a terminal to do it in.
func (d *Dispatcher) editInTerminal(ctx context.Context, actionID string, rec domain.Record) (Result, error) {
	if d.hasUIHook() || !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		return Result{}, fmt.Errorf("there is no terminal for an editor here. Use bright view export %s, change the text, and give it to bright view apply (view.export and view.apply in MCP)", rec.ID)
	}
	editor := cmp.Or(strings.TrimSpace(os.Getenv("VISUAL")), strings.TrimSpace(os.Getenv("EDITOR")), "vi")
	open := func(path string) error {
		cmd := exec.CommandContext(ctx, "sh", "-c", editor+` "$1"`, "sh", path) // an editor may come with options
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		return cmd.Run()
	}
	return d.editView(ctx, actionID, rec, open, os.Stdin, os.Stdout)
}

// editView lets open change a file with the view, and saves it. After an error the file
// opens again, unless the answer on in is q. The file goes when the view is saved.
func (d *Dispatcher) editView(ctx context.Context, actionID string, rec domain.Record, open func(path string) error, in io.Reader, out io.Writer) (Result, error) {
	f, err := os.CreateTemp("", "bright-view-*.json")
	if err != nil {
		return Result{}, err
	}
	path, before := f.Name(), exportView(rec)
	_, err = f.WriteString(before)
	if err := errors.Join(err, f.Close()); err != nil {
		return Result{}, err
	}
	kept := func(err error) error {
		return fmt.Errorf("%w\nYour text is in %s. bright view apply --file %s saves it", err, path, path)
	}
	answers := bufio.NewReader(in)
	for {
		if err := open(path); err != nil {
			return Result{}, kept(fmt.Errorf("the editor stopped with an error: %w", err))
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return Result{}, err
		}
		if string(raw) == before {
			return Result{ActionID: actionID, Message: "Nothing changed in " + rec.ID, Done: rec}, os.Remove(path)
		}
		saved, err := d.applyJSON(ctx, string(raw), rec.ID)
		if err == nil {
			return Result{ActionID: actionID, Message: "Saved " + rec.ID, Done: saved}, os.Remove(path)
		}
		if errors.Is(err, errViewChanged) {
			return Result{}, kept(err)
		}
		fmt.Fprintf(out, "\n%v\n\nEnter opens your text again, q stops: ", err)
		answer, readErr := answers.ReadString('\n')
		if readErr != nil || strings.HasPrefix(strings.ToLower(strings.TrimSpace(answer)), "q") {
			return Result{}, kept(errors.New("not saved"))
		}
	}
}
