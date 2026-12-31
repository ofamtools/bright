package dispatch

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// navigationPage resolves a page independently of whether the rail currently
// contains it. An explicit page: reference also disambiguates a custom page
// whose title or slug matches a built-in.
func (d *Dispatcher) navigationPage(ctx context.Context, what string) (name, title, setting string, err error) {
	what = strings.TrimSpace(what)
	if id, ok := strings.CutPrefix(what, "page:"); ok {
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "page", ID: id})
		return what, rec.Title(), "", err
	}
	var matches []domain.BuiltinPage
	for _, p := range append(domain.MainPages(), domain.MorePages()...) {
		token := cmp.Or(p.Token, p.ID)
		if token == what || p.ID == what {
			return token, p.Title, p.Setting, nil
		}
		if strings.EqualFold(p.Title, what) {
			matches = append(matches, p)
		}
	}
	pages, err := d.store.List(ctx, domain.Query{Kind: "page"})
	if err != nil {
		return "", "", "", err
	}
	for _, rec := range pages {
		token := "page:" + rec.ID
		if rec.ID == what {
			return token, rec.Title(), "", nil
		}
		if strings.EqualFold(rec.Title(), what) || strings.EqualFold(rec.StringProp("slug"), what) && what != "" {
			matches = append(matches, domain.BuiltinPage{ID: token, Title: rec.Title()})
		}
	}
	switch len(matches) {
	case 0:
		// A displayed title can differ from the one in the catalog.
		rows, err := d.pageRows(ctx)
		if err != nil {
			return "", "", "", err
		}
		l := d.pageOrderView(ctx).Layout(rows)
		key, err := orderName(l, what)
		if err != nil {
			return "", "", "", err
		}
		if _, group := domain.GroupKey(key); group {
			return key, l.Title(key), "", nil
		}
		for _, p := range append(domain.MainPages(), domain.MorePages()...) {
			if cmp.Or(p.Token, p.ID) == key {
				return key, l.Title(key), p.Setting, nil
			}
		}
		return "", "", "", fmt.Errorf("unknown page %q", what)
	case 1:
		p := matches[0]
		return cmp.Or(p.Token, p.ID), p.Title, p.Setting, nil
	default:
		return "", "", "", fmt.Errorf("more than one page matches %q", what)
	}
}

// changePage updates ordinary properties so pinning and visibility are
// independent of each other and of the saved order, including fixed order.
func (d *Dispatcher) changePage(ctx context.Context, action, what, after string) (Result, error) {
	name, title, setting, err := d.navigationPage(ctx, what)
	if err != nil {
		return Result{}, err
	}
	if _, head := domain.GroupKey(name); head {
		switch action {
		case "page.hide":
			return d.hideGroup(ctx, name, title)
		case "page.show", "page.unhide":
			return d.unhidePage(ctx, name, after)
		default:
			return Result{}, fmt.Errorf("%s is a group", title)
		}
	}
	var ref domain.Ref
	var prop, message string
	var value any
	switch action {
	case "page.pin", "page.unpin":
		on := action == "page.pin"
		ref, prop, value = pinned(pinEdit{token: name, on: on}, d.store.SettingString(ctx, "ui.pinned_pages", ""))
		message = "Unpinned " + title
		if on {
			message = "Pinned " + title
		}
	default:
		hide := action == "page.hide"
		if id, ok := strings.CutPrefix(name, "page:"); ok {
			ref, prop, value = domain.Ref{Kind: "page", ID: id}, "hidden", hide
		} else if setting != "" {
			ref, prop, value = domain.Ref{Kind: "setting", ID: setting}, "value", !hide
		} else {
			ref, prop = domain.Ref{Kind: "setting", ID: domain.HiddenPagesSetting}, "value"
			value = pageTokenList(d.store.SettingString(ctx, ref.ID, ""), name, hide)
		}
		message = title + " is hidden"
		if !hide {
			message = title + " is visible"
			// Older/manual lists can name a page that also has a dedicated switch.
			if setting != "" {
				off := d.store.SettingString(ctx, domain.HiddenPagesSetting, "")
				if slices.Contains(domain.PinTokens(off), name) {
					if _, err := d.setPropertyWithRules(ctx, domain.Ref{Kind: "setting", ID: domain.HiddenPagesSetting}, "value", pageTokenList(off, name, false)); err != nil {
						return Result{}, err
					}
				}
			}
			order := domain.ParsePageOrder(d.store.SettingString(ctx, domain.PageOrderSetting, ""))
			if order.IsHidden(name) {
				order.Hide(name, false)
				if _, err := d.setPropertyWithRules(ctx, pageOrderRef, "value", order.Text()); err != nil {
					return Result{}, err
				}
			}
		}
	}
	rec, err := d.store.Get(ctx, ref)
	if err != nil {
		return Result{}, err
	}
	if rec.StringProp(prop) != domain.FormatValue(value) {
		rec, err = d.setPropertyWithRules(ctx, ref, prop, value)
		if err != nil {
			return Result{}, err
		}
	}
	if action == "page.unhide" {
		rows, err := d.pageRows(ctx)
		if err != nil {
			return Result{}, err
		}
		layout := d.pageOrderView(ctx).Layout(rows)
		if row, listed := layout.Row(name); (!listed || row.From == domain.PagesNew) && d.pageOrderView(ctx).Own {
			return d.unhidePage(ctx, name, after)
		}
		message = placed(name)(layout)
	}
	return Result{Message: message, Done: rec}, nil
}

func pageTokenList(text, name string, on bool) string {
	all := domain.PinTokens(text)
	if on && !slices.Contains(all, name) {
		all = append(all, name)
	}
	if !on {
		all = slices.DeleteFunc(all, func(t string) bool { return t == name })
	}
	return strings.Join(all, ",")
}

func navigationChange(n domain.UndoNode) bool {
	switch n.Ref.Kind {
	case "page":
		return slices.ContainsFunc(n.Changes, func(c domain.FieldChange) bool { return c.Field == "pinned" || c.Field == "hidden" })
	case "setting":
		return n.Ref.ID == "ui.pinned_pages" || n.Ref.ID == domain.HiddenPagesSetting || slices.ContainsFunc(domain.MorePages(), func(p domain.BuiltinPage) bool { return p.Setting == n.Ref.ID })
	}
	return false
}
