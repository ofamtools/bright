package dispatch

import (
	"context"
	"fmt"
	"strings"

	"bright/internal/domain"
)

func (d *Dispatcher) dispatchRegisterAction(ctx context.Context, actionID string, args map[string]any) (Result, bool, error) {
	switch actionID {
	case "register.list":
		entries := d.registers.List()
		if clip := strings.TrimSpace(ReadClipboard()); clip != "" {
			entries = append(entries, domain.RegisterEntry{
				Name:  domain.RegClipboard,
				Kind:  domain.RegisterText,
				Text:  clip,
				Label: "System clipboard",
			})
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("%d register(s)", len(entries)),
			Data:     entries,
		}, true, nil

	case "register.show":
		reg := strArg(args, "register")
		if reg == "" {
			reg = domain.RegUnnamed
		}
		slot, _, ok := domain.NormalizeRegisterName(reg)
		if !ok {
			return Result{}, true, fmt.Errorf("invalid register %q", reg)
		}
		if slot == domain.RegClipboard {
			clip := ReadClipboard()
			entry := domain.RegisterEntry{Name: domain.RegClipboard, Kind: domain.RegisterText, Text: clip, Label: "System clipboard"}
			return Result{ActionID: actionID, Message: fmt.Sprintf("Register %s: %s", domain.FormatRegisterName(slot), entry.Preview()), Data: entry}, true, nil
		}
		entry, found := d.registers.Get(slot)
		if !found {
			return Result{ActionID: actionID, Message: fmt.Sprintf("Register %s is empty", domain.FormatRegisterName(slot))}, true, nil
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("Register %s (%s): %s", domain.FormatRegisterName(slot), entry.Kind, entry.Preview()),
			Data:     entry,
		}, true, nil

	case "register.set":
		reg := strArg(args, "register")
		if reg == "" {
			reg = domain.RegUnnamed
		}
		text := strArg(args, "text")
		if text == "" {
			return Result{}, true, fmt.Errorf("text is required")
		}
		kind := domain.RegisterKind(strings.TrimSpace(strArg(args, "kind")))
		if kind == "" {
			kind = domain.RegisterText
		}
		entry := domain.RegisterEntry{
			Kind:  kind,
			Text:  text,
			Label: strings.TrimSpace(strArg(args, "label")),
		}
		if kind == domain.RegisterAttachment || kind == domain.RegisterFile {
			clean := strings.TrimPrefix(strings.TrimSpace(text), "@")
			entry.Text = clean
			entry.Token = "@" + clean
		}
		stored := d.registers.Store(reg, entry)
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("Stored in register %s: %s", domain.FormatRegisterName(stored.Name), stored.Preview()),
			Done:     stored,
		}, true, nil

	case "register.clear":
		reg := strings.TrimSpace(strArg(args, "register"))
		d.registers.Clear(reg)
		if reg == "" {
			return Result{ActionID: actionID, Message: "Cleared all registers", Done: true}, true, nil
		}
		return Result{ActionID: actionID, Message: "Cleared register " + domain.FormatRegisterName(reg), Done: reg}, true, nil
	}
	return Result{}, false, nil
}
