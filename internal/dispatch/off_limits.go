package dispatch

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"bright/internal/domain"
)

type offLimitsEntry struct {
	Entry string `json:"entry"`
	Means string `json:"means"`
}

type offLimitsView struct {
	Entries  []offLimitsEntry `json:"entries"`
	Known    []string         `json:"known"`              // what could be on the list here
	NotKnown []string         `json:"notKnown,omitempty"` // records that do not say their brand or where they run
}

func (d *Dispatcher) dispatchOffLimits(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	list, err := d.store.OffLimits(ctx)
	if err != nil {
		return Result{}, err
	}
	entry := domain.OffLimitsEntry(strArg(args, "entry"))
	switch actionID {
	case "offlimits.list":
		return d.listOffLimits(ctx, list)
	case "record.toggle_off_limits":
		rec, err := d.store.Get(ctx, domain.Ref{Kind: strArg(args, "kind"), ID: strArg(args, "id")})
		if err != nil {
			return Result{}, err
		}
		if rec.Kind != "harness" && rec.Kind != "profile" {
			return Result{}, errors.New("only an agent program or a model profile can be off limits")
		}
		by := list.BlockedBy(rec)
		if entry = list.EntryFor(rec); by == "" {
			return d.addOffLimits(ctx, actionID, list, entry)
		}
		if !list.BlocksOnly(by, rec) {
			return Result{}, fmt.Errorf("%s is off limits by “%s”, which blocks %s. %s", rec.Title(), by, list.Means(by), domain.OffLimitsWhere(by))
		}
		return d.removeOffLimits(ctx, actionID, list, by)
	}
	if entry == "" || strings.Contains(entry, ",") {
		return Result{}, errors.New("say what with entry: brand:NAME, program:NAME, model:NAME or online")
	}
	if actionID == "offlimits.add" {
		return d.addOffLimits(ctx, actionID, list, entry)
	}
	return d.removeOffLimits(ctx, actionID, list, entry)
}

func (d *Dispatcher) addOffLimits(ctx context.Context, actionID string, list domain.OffLimits, entry string) (Result, error) {
	if list.Has(entry) {
		return Result{ActionID: actionID, Message: entry + " is off limits already"}, nil
	}
	res, err := d.saveOffLimits(ctx, actionID, list, append(list.Entries(), entry))
	if err != nil {
		return Result{}, err
	}
	said := []string{"Off limits now: " + list.Means(entry) + "."}
	if res.Message != "" {
		said = append(said, res.Message)
	}
	if !list.Knows(entry) {
		said = append(said, "Nothing here has the name “"+entry+"” yet. What Bright knows: "+strings.Join(list.Known(), ", ")+".")
	}
	res.Message = strings.Join(append(said, "Agents that run already finish."), " ")
	return res, nil
}

func (d *Dispatcher) removeOffLimits(ctx context.Context, actionID string, list domain.OffLimits, entry string) (Result, error) {
	if !list.Has(entry) {
		return Result{}, fmt.Errorf("“%s” is not on the list of what is off limits. On it: %s", entry, strings.Join(list.Entries(), ", "))
	}
	left := slices.DeleteFunc(list.Entries(), func(e string) bool { return strings.EqualFold(e, entry) })
	res, err := d.saveOffLimits(ctx, actionID, list, left)
	res.Message = "Allowed again: " + list.Means(entry)
	return res, err
}

// saveOffLimits says in its message when the default program is blocked from now on.
func (d *Dispatcher) saveOffLimits(ctx context.Context, actionID string, before domain.OffLimits, entries []string) (Result, error) {
	known := d.defaultBlocked(ctx, before)
	rec, err := d.setPropertyWithRules(ctx, domain.Ref{Kind: "setting", ID: domain.OffLimitsSetting}, "value", strings.Join(entries, ","))
	if err != nil {
		return Result{}, err
	}
	res := Result{ActionID: actionID, Data: map[string]any{"entries": entries}}
	if known == "" { // otherwise the person knows that already
		res.Message = strings.Join(d.blockedChoice(ctx, rec), " ")
	}
	return res, nil
}

func (d *Dispatcher) listOffLimits(ctx context.Context, list domain.OffLimits) (Result, error) {
	view := offLimitsView{Entries: []offLimitsEntry{}, Known: list.Known()}
	lines := []string{"Nothing is off limits on this machine"}
	if !list.Empty() {
		lines[0] = "Off limits on this machine:"
	}
	for _, e := range list.Entries() {
		view.Entries = append(view.Entries, offLimitsEntry{Entry: e, Means: list.Means(e)})
		lines = append(lines, "  "+e+"  "+list.Means(e))
	}
	for _, kind := range []string{"harness", "profile"} {
		recs, err := d.store.List(ctx, domain.Query{Kind: kind})
		if err != nil {
			return Result{}, err
		}
		for _, rec := range recs {
			if missing := list.FactsMissing(rec); len(missing) > 0 {
				view.NotKnown = append(view.NotKnown, fmt.Sprintf("%s: %s not known. Fill it in: bright record set --kind %s --id %s --key %s --value …",
					rec.Title(), strings.Join(missing, " and "), rec.Kind, rec.ID, missing[0]))
			}
		}
	}
	lines = append(lines, view.NotKnown...)
	lines = append(lines, "Could be on the list: "+strings.Join(view.Known, ", "))
	return Result{ActionID: "offlimits.list", Message: strings.Join(lines, "\n"), Data: view}, nil
}
