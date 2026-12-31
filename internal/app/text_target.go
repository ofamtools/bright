package app

import (
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/form"
	"ofam.dev/mabuchii/internal/page/input"
	"ofam.dev/o-edit/textedit"
)

// textTarget is a pure value-object adapter over any editable textbox in Mabuchii
// (Reply, Input modal, Form field, Feed composer, Tasks outline/hub, Checklists,
// Questions/Decisions, Picker/Dropdown filter, Palette/Actions, inline search).
type textTarget struct {
	name       string
	allowSlash bool
	inInsert   bool
	around     func() (before, after string)
	replace    func(back int, text string)
}

func (t textTarget) label() string  { return t.name }
func (t textTarget) isInsert() bool { return t.inInsert }
func (t textTarget) beforeCaret() string {
	if t.around == nil {
		return ""
	}
	before, _ := t.around()
	return before
}

func (t textTarget) insert(text string, asAttachment bool) {
	if t.replace == nil || text == "" {
		return
	}
	ins := text
	if asAttachment {
		var before, after string
		if t.around != nil {
			before, after = t.around()
		}
		ins = FormatAttachmentToken(before, after, text)
	}
	t.replace(0, ins)
}

func (t textTarget) replaceToken(back int, text string, asAttachment bool) {
	if t.replace == nil {
		return
	}
	ins := text
	if asAttachment {
		var before, after string
		if t.around != nil {
			before, after = t.around()
			if back > 0 {
				runes := []rune(before)
				if back <= len(runes) {
					before = string(runes[:len(runes)-back])
				} else {
					before = ""
				}
			}
		}
		ins = FormatAttachmentToken(before, after, text)
	}
	t.replace(back, ins)
}

func (a *App) activeTextTarget(allowModalNormal bool) (textTarget, bool) {
	// 1. Reply box (always insert while focused)
	if a.replyFocused() {
		return textTarget{
			name:       "reply",
			allowSlash: true,
			inInsert:   true,
			around: func() (string, string) {
				cur, _ := a.reply.Caret()
				return textAroundCaret(a.reply.Text(), cur)
			},
			replace: func(back int, text string) {
				a.reply.ReplaceBeforeCaret(back, text)
			},
		}, true
	}

	// 2. Input dialog (insert mode, or normal mode when allowModalNormal is true)
	if ip, ok := a.over.activeInputPage(); ok {
		editing := ip.Facts(nil).Editing
		if editing || allowModalNormal {
			return a.inputPageTarget(ip, editing), true
		}
		return textTarget{}, false
	}

	// 2b. Dictation dialog transcript textbox (insert mode, or normal mode when allowModalNormal is true)
	if a.ui.currentOverlay() == overlayDictation {
		if dp, ok := a.hosted.dialogOf(overlayDictation); ok {
			editing := dp.Facts(nil).Editing
			if editing || allowModalNormal {
				return a.dialogPageTarget(dp, "dictation", true, editing), true
			}
		}
		return textTarget{}, false
	}

	// 3. Form modal (editing text field, or focused text field in normal mode when allowModalNormal)
	if fp, ok := a.over.activeFormPage(); ok {
		if fp.EditingText() {
			return a.formEditingTarget(fp), true
		}
		if allowModalNormal {
			if tgt, okF := a.formFieldNormalTarget(fp); okF {
				return tgt, true
			}
		}
		return textTarget{}, false
	}

	// 3b. Launch modal prompt field (insert mode, or normal mode when allowModalNormal is true)
	if lp, ok := a.over.activeLaunchPage(); ok {
		if lp.AllowPromptEdit() && (lp.Editing() || allowModalNormal) {
			return a.launchPageTarget(lp), true
		}
		return textTarget{}, false
	}

	// 4. Dropdown / Picker dialogs (filter bar; slash stays literal)
	if dd, ok := a.over.activeDropdownPage(); ok {
		editing := dd.Facts(nil).Editing
		if editing || allowModalNormal {
			return a.dialogPageTarget(dd, "dropdown", false, editing), true
		}
		return textTarget{}, false
	}
	if ov := a.ui.currentOverlay(); isPickerOverlay(ov) {
		if p, ok := a.hosted.modal(ov); ok {
			editing := p.Facts(newPageSnapshot(a)).Editing
			if editing || allowModalNormal {
				return a.dialogPageTarget(p, string(ov), false, editing), true
			}
		}
		return textTarget{}, false
	}

	// 5. Generic shell input buffers (palette, actions, inline `/` search)
	if buf := a.inputBuffer(); buf != nil {
		editing := a.inputMode() == "insert"
		if editing || allowModalNormal {
			return a.ui.bufferTarget(buf, "buffer", false, editing), true
		}
		return textTarget{}, false
	}

	// 6. Tasks / Checklist / Reusable Page modal inline editor
	if kind := a.ui.inlineModal(); kind != overlayNone {
		if f, ok := a.modalFacts(kind); ok && f.Editing {
			name := "tasks_modal"
			switch kind {
			case overlayChecklist:
				name = "checklist_modal"
			case overlayPage:
				name = "page_modal"
			}
			return a.modalEditTarget(kind, name, true), true
		}
		return textTarget{}, false
	}

	// 7. Hosted page search box
	if a.pageSearching() {
		pid := a.ui.currentPage()
		return textTarget{
			name:       "search",
			allowSlash: false,
			inInsert:   true,
			around: func() (string, string) {
				box, ok := a.pageSearchBox()
				if !ok {
					return "", ""
				}
				return textAroundCaret(box.Text, box.Caret)
			},
			replace: func(back int, text string) {
				for range back {
					a.tell(pid, page.Search{Op: "backspace"})
				}
				if text != "" {
					a.tell(pid, page.Search{Paste: text})
				}
			},
		}, true
	}

	// 8. Feed composer (in insert mode, or normal mode on Feed when allowModalNormal)
	if a.ui.currentPage() == pageFeed && !a.ui.hasOverlay() {
		editing := a.pageEditing()
		if editing || allowModalNormal {
			return textTarget{
				name:       "composer",
				allowSlash: true,
				inInsert:   editing,
				around: func() (string, string) {
					return a.composer.TextAroundCaret()
				},
				replace: func(back int, text string) {
					a.composer.ReplaceBeforeCaret(back, text)
					a.saveComposerDraft()
				},
			}, true
		}
	}

	// 8b. Dashboard One-Prompt Omni-Composer (when allowModalNormal and composer is enabled)
	if a.ui.currentPage() == pageDashboard && !a.ui.hasOverlay() && !a.pageEditing() && allowModalNormal && a.ui.settingBool(domain.DashboardOmniComposerSetting, true) {
		return a.dashboardComposerTarget(false), true
	}

	// 9. Any other hosted page currently editing text (Tasks outline/hub, Checklists, Questions, Decisions)
	if !a.ui.hasOverlay() && a.pageEditing() {
		pid := a.ui.currentPage()
		return textTarget{
			name:       string(pid),
			allowSlash: true,
			inInsert:   true,
			around: func() (string, string) {
				f, ok := a.factsOf(pid)
				if !ok {
					return "", ""
				}
				return textAroundCaret(f.EditText, f.Caret)
			},
			replace: func(back int, text string) {
				a.tell(pid, page.ReplaceText{Back: back, Text: text})
			},
		}, true
	}

	return textTarget{}, false
}

func (a *App) inputPageTarget(ip *input.Page, inInsert bool) textTarget {
	return textTarget{
		name:       "input",
		allowSlash: true,
		inInsert:   inInsert,
		around: func() (string, string) {
			return ip.TextAroundCaret()
		},
		replace: func(back int, text string) {
			a.do(ip, page.ReplaceText{Back: back, Text: text})
		},
	}
}

func (a *App) formEditingTarget(fp *form.Page) textTarget {
	return textTarget{
		name:       "form",
		allowSlash: true,
		inInsert:   true,
		around: func() (string, string) {
			return fp.EditTextAroundCaret()
		},
		replace: func(back int, text string) {
			a.do(fp, page.ReplaceText{Back: back, Text: text})
		},
	}
}

func (a *App) launchPageTarget(lp *form.Launch) textTarget {
	return textTarget{
		name:       "launch_prompt",
		allowSlash: true,
		inInsert:   lp.Editing(),
		around: func() (string, string) {
			return lp.PromptTextAroundCaret()
		},
		replace: func(back int, text string) {
			a.do(lp, page.ReplaceText{Back: back, Text: text})
		},
	}
}

func isFormTextField(fld form.Field) bool {
	if fld.IsAddRow || form.Structured(fld) {
		return false
	}
	switch fld.Type {
	case domain.PropBool, domain.PropEnum, domain.PropMultiEnum, domain.PropRef, domain.PropTags:
		return false
	default:
		return true
	}
}

func (a *App) formFieldNormalTarget(fp *form.Page) (textTarget, bool) {
	fields := fp.Fields()
	idx := fp.FieldIndex()
	if idx < 0 || idx >= len(fields) {
		return textTarget{}, false
	}
	fld := fields[idx]
	if !isFormTextField(fld) {
		return textTarget{}, false
	}
	return textTarget{
		name:       "form_field",
		allowSlash: true,
		inInsert:   false,
		around: func() (string, string) {
			cur := fp.Fields()
			if idx >= len(cur) {
				return "", ""
			}
			return domain.FormatValue(cur[idx].Value), ""
		},
		replace: func(back int, text string) {
			cur := fp.Fields()
			if idx >= len(cur) {
				return
			}
			existing := domain.FormatValue(cur[idx].Value)
			runes := []rune(existing)
			if back > 0 {
				if back < len(runes) {
					runes = runes[:len(runes)-back]
				} else {
					runes = nil
				}
			}
			next := string(runes) + text
			a.do(fp, form.SetField(idx, next))
			if !fp.IsDraft() && !fp.IsEditing() {
				a.commitFormFieldValueFor(fp, idx, cur[idx].Name, next)
			}
		},
	}, true
}

func (a *App) commitFormFieldValueFor(fp *form.Page, idx int, name string, newVal any) {
	updated, did, err := a.setProperty(fp.Record().Ref(), name, newVal)
	if err != nil {
		a.ui.setStatus(err.Error(), true)
		return
	}
	if !updated.Ref().IsZero() {
		a.do(fp, form.SyncRecord(updated))
	}
	a.ui.setStatus(did, false)
	a.refreshCacheIfNeeded()
}

func (a *App) dialogPageTarget(p page.Page, name string, allowSlash, inInsert bool) textTarget {
	return textTarget{
		name:       name,
		allowSlash: allowSlash,
		inInsert:   inInsert,
		around: func() (string, string) {
			f := p.Facts(newPageSnapshot(a))
			return textAroundCaret(f.EditText, f.Caret)
		},
		replace: func(back int, text string) {
			a.do(p, page.ReplaceText{Back: back, Text: text})
		},
	}
}

func (u *uiState) bufferTarget(buf *textedit.Buffer, name string, allowSlash, inInsert bool) textTarget {
	return textTarget{
		name:       name,
		allowSlash: allowSlash,
		inInsert:   inInsert,
		around: func() (string, string) {
			return textAroundCaret(buf.String(), buf.Cursor())
		},
		replace: func(back int, text string) {
			buf.ReplaceBeforeCaret(back, text)
			u.afterInput(buf)
		},
	}
}

func (a *App) modalEditTarget(kind overlayKind, name string, allowSlash bool) textTarget {
	return textTarget{
		name:       name,
		allowSlash: allowSlash,
		inInsert:   true,
		around: func() (string, string) {
			f, ok := a.modalFacts(kind)
			if !ok {
				return "", ""
			}
			return textAroundCaret(f.EditText, f.Caret)
		},
		replace: func(back int, text string) {
			a.tellModal(kind, page.ReplaceText{Back: back, Text: text})
		},
	}
}

// tokenPrefixBeforeCaret detects an active @, /, $, or # prefix before the caret.
func (t textTarget) tokenPrefixBeforeCaret() (domain.InputPrefixMatch, bool) {
	if t.around == nil {
		return domain.InputPrefixMatch{}, false
	}
	before, _ := t.around()
	return domain.DetectInputPrefix(before, t.allowSlash)
}

func formatContextInsertValue(rec domain.Record) (text string, asAttachment bool) {
	switch rec.Kind {
	case "attachment", "file", "dir":
		if p := strings.TrimSpace(rec.StringProp("path")); p != "" {
			return p, true
		}
	case "link", "pr":
		if u := strings.TrimSpace(rec.StringProp("url")); u != "" {
			return u, false
		}
	case "command":
		if c := strings.TrimSpace(rec.StringProp("command")); c != "" {
			return c, false
		}
	case "service":
		if u := strings.TrimSpace(rec.StringProp("url")); u != "" {
			return u, false
		}
		if c := strings.TrimSpace(rec.StringProp("command")); c != "" {
			return c, false
		}
	case "context", "snippet", "document":
		if body := strings.TrimSpace(rec.StringProp("body")); body != "" {
			return body, false
		}
		if p := strings.TrimSpace(rec.StringProp("path")); p != "" {
			return p, true
		}
	case "task":
		if body := strings.TrimSpace(rec.TaskBody()); body != "" {
			return body, false
		}
	}
	if p := strings.TrimSpace(rec.StringProp("path")); p != "" {
		return p, true
	}
	if u := strings.TrimSpace(rec.StringProp("url")); u != "" {
		return u, false
	}
	if body := strings.TrimSpace(rec.StringProp("body")); body != "" {
		return body, false
	}
	return rec.Title(), false
}
