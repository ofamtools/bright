package whatsnew

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/value"
)

func (p *Page) winOf(s page.Snapshot) window {
	win := windowOf(s)
	if p.inside {
		return win.updatedBy("u")
	}
	return win
}

func (p *Page) readList(s page.Snapshot) declarative.Reading {
	p.recs = p.entries(s)
	win := p.winOf(s)
	border := win.border(p.recs)
	newer := win.coming(p.recs)

	freshByVer := map[string]int{}
	for _, r := range p.recs {
		v := r.StringProp("version")
		if !win.newer(v) && stateOf(r) == domain.ChangeNew {
			freshByVer[v]++
		}
	}

	out := make([]declarative.Line, len(p.recs))
	for i, rec := range p.recs {
		ver := rec.StringProp("version")
		isBorder := i == border
		height := 1
		if isBorder {
			height = 3
		}
		out[i] = declarative.Line{
			Key:     rec.ID,
			Section: ver,
			Heading: true,
			Height:  height,
			Record:  rec,
			Values: func() []value.Field {
				w, _ := p.host.Size()
				innerW := w - 8
				if p.inside {
					innerW = w - 4
				}
				starred := s != nil && s.Starred(rec)
				state := stateOf(rec)
				mark, word, col := win.lookTone(rec)
				titleTone := "dim"
				isNew := false
				switch {
				case win.afterUpdate(rec):
					titleTone = win.textTone()
				case state == domain.ChangeNew:
					titleTone, isNew = "text", true
				}
				steps := "–"
				if n := len(domain.ChangeSteps(rec.StringProp("steps"))); n > 0 {
					steps = fmt.Sprint(n)
				}
				stepsPadded := strings.Repeat(" ", max(0, 5-utf8.RuneCountInString(steps))) + steps

				inBadge, verHead := win.versionHeader(ver, innerW)
				var rest []declarative.Word
				rest = append(rest, declarative.Word{Text: rec.StringProp("releasedAt") + "  ", Tone: "muted", Cut: true})
				if fresh := freshByVer[ver]; fresh > 0 {
					rest = append(rest, declarative.Word{Text: fmt.Sprintf("%d new  ", fresh), Tone: "sky", Bold: true, Cut: true})
				}
				rest = append(rest, richToWords(s, rec.StringProp("release"), "dim")...)

				fields := []value.Field{
					declarative.Text("version", ver),
					declarative.Flag("isBorder", isBorder),
					declarative.Text("inBadge", inBadge),
					declarative.Words("verHead", verHead...),
					declarative.Flag("isHere", win.runs(ver)),
					declarative.Words("verRest", rest...),
					declarative.Flag("starred", starred),
					declarative.Flag("inBar", win.hasBar(ver)),
					declarative.Toned("mark", string(mark), col),
					declarative.Toned("title", said(s, rec, rec.Title()), titleTone),
					declarative.Flag("isNew", isNew),
					declarative.Text("feature", rec.StringProp("feature")),
					declarative.Text("steps", stepsPadded),
					declarative.Toned("stateWord", word, col),
				}
				if isBorder {
					fields = append(fields, declarative.Text("borderLine", win.borderText(w, newer)))
				}
				return fields
			},
		}
	}
	return declarative.Reading{
		Lines:  out,
		Values: func() []value.Field { return p.listValues(s, win, border, newer) },
	}
}

func (p *Page) listValues(s page.Snapshot, win window, border int, newer Coming) []value.Field {
	w, _ := p.host.Size()
	contentW := w - 6
	if p.inside {
		contentW = w - 2
	}
	fresh, broken, all := 0, 0, 0
	allRecs := changesIn(s, "")
	for _, rec := range allRecs {
		all++
		switch stateOf(rec) {
		case domain.ChangeNew:
			fresh++
		case domain.ChangeBroken:
			broken++
		}
	}
	allChip := fmt.Sprintf(" All %d ", all)
	tryChip := fmt.Sprintf(" New and broken %d ", fresh+broken)
	brokenChip := ""
	left := utf8.RuneCountInString(allChip) + 1 + utf8.RuneCountInString(tryChip)
	if !p.tabbed && !p.inside {
		left += len("What's new") + 3
	}
	if broken > 0 && left < contentW-12 {
		brokenChip = fmt.Sprintf("  ✖ %d broken", broken)
	}
	winSign := ""
	if win.known() {
		allNewer, daemon := win.coming(allRecs), daemonOf(s)
		for _, sign := range []string{win.sign(allNewer, daemon, true), win.sign(allNewer, daemon, false)} {
			if contentW-utf8.RuneCountInString(sign) > left+14 {
				winSign = sign
				break
			}
		}
	}
	open := whatsNewKey(s, "open", "enter")
	worksHint := page.Hint("works", whatsNewKey(s, "works", "w"))
	brokenHint := page.Hint("broken", whatsNewKey(s, "broken", "b"))
	tryK := p.tryKey()
	if !p.inside {
		tryK = whatsNewKey(s, "try", "t y")
	}
	release := ""
	if _, ok := releasesOn(s); ok {
		release = page.Hint("its release", page.MotionKey(s, "column", 1, "l"))
	}
	hint := page.JoinHints(
		page.Hint("opens an entry", open),
		release,
		page.Hint("takes you there", tryK),
		worksHint,
		brokenHint,
		page.Hint("new and broken only", page.ActionKeyIn(s, "ui.subtab.cycle", "minor.trait.tabs", "tab")),
	)
	if p.open {
		again := ""
		if !p.inside {
			again = page.Hint("new again", whatsNewKey(s, "new", "u"))
		}
		hint = page.JoinHints(
			page.Hint("takes you there", open),
			page.HintWith(" ", "next and previous", page.MotionKey(s, "row", 1, "j"), page.MotionKey(s, "row", -1, "k")),
			worksHint,
			brokenHint,
			again,
			page.Hint("its setting", whatsNewKey(s, "setting", "S")),
			page.Hint("list", "esc"),
		)
	}
	emptyText := "No entries yet. Mabuchii makes them from the changelog when a new version starts."
	if p.onlyToTry {
		emptyText = "Nothing new and nothing broken. tab shows every entry."
	} else if p.search(s) != "" {
		emptyText = "No entry matches the search. esc clears it."
	}
	tailBorder := border == len(p.recs) && len(p.recs) > 0
	out := []value.Field{
		declarative.Flag("inside", p.inside),
		declarative.Flag("tabbed", p.tabbed),
		declarative.Flag("onlyToTry", p.onlyToTry),
		declarative.Flag("opened", p.open),
		declarative.Flag("stateWide", border >= 0 && contentW >= 56),
		declarative.Text("allChip", allChip),
		declarative.Text("tryChip", tryChip),
		declarative.Text("brokenChip", brokenChip),
		declarative.Text("winSign", winSign),
		declarative.Text("hint", hint),
		declarative.Text("emptyText", emptyText),
		declarative.Flag("tailBorder", tailBorder),
	}
	if tailBorder {
		out = append(out, declarative.Text("tailBorderLine", win.borderText(w, newer)))
	}
	return out
}

type entryLine struct {
	label, lead, text string
	leadTone, tone    string
}

func entryLines(s page.Snapshot, rec domain.Record, width int) []entryLine {
	var out []entryLine
	section := func(label, text, tone string) {
		for i, part := range wrapRich(text, width) {
			l := entryLine{text: part, tone: tone}
			if i == 0 {
				l.label = label
			}
			out = append(out, l)
		}
		if strings.TrimSpace(text) != "" {
			out = append(out, entryLine{})
		}
	}
	section("CHANGED", said(s, rec, rec.StringProp("changed")), "text")
	section("GET THERE", said(s, rec, rec.StringProp("where")), "text")
	steps := domain.ChangeSteps(rec.StringProp("steps"))
	if w, ok := s.(page.PageWords); ok {
		steps = w.StepsWithPageKeys(rec.StringProp("version"), steps)
	}
	keyW := 0
	for _, st := range steps {
		keyW = max(keyW, utf8.RuneCountInString(st.Key))
	}
	keyW = min(keyW, 14)
	for i, st := range steps {
		parts := wrapRich(st.Does, width-keyW-2)
		for j, part := range parts {
			l := entryLine{text: part, tone: "text", leadTone: "amber"}
			if j == 0 {
				l.lead = fmt.Sprintf("%-*s", keyW, st.Key)
				if st.Key == "" {
					l.lead = fmt.Sprintf("%-*s", keyW, "·")
					l.leadTone = "muted"
				}
			} else {
				l.lead = strings.Repeat(" ", keyW)
			}
			if i == 0 && j == 0 {
				l.label = fmt.Sprintf("STEPS %d", len(steps))
			}
			out = append(out, l)
		}
	}
	if len(steps) > 0 {
		out = append(out, entryLine{})
	}
	look := "LOOK FOR"
	if len(steps) == 0 {
		look = "LOOK AT"
	}
	section(look, said(s, rec, rec.StringProp("look")), "text")
	section("EXPECT", said(s, rec, rec.StringProp("expect")), "text")
	if id := rec.StringProp("setting"); id != "" {
		section("TURN OFF", page.JoinHints("`"+id+"`", page.Hint("opens it", whatsNewKey(s, "setting", "S"))), "dim")
	}
	section("NOTE", rec.StringProp("note"), "amber")
	if id := rec.StringProp("taskId"); id != "" {
		section("TASK", s.TaskTitle(id), "text")
	}
	release := strings.TrimSpace(rec.StringProp("version") + " · " + rec.StringProp("releasedAt"))
	if f := rec.StringProp("feature"); f != "" {
		release += " · " + f
	}
	section("RELEASE", release, "dim")
	return out
}

func (p *Page) currentEntryRec() (domain.Record, bool) {
	if p.relVersion != "" {
		return p.relChange()
	}
	return p.focused()
}

func (p *Page) readEntry(s page.Snapshot) declarative.Reading {
	rec, ok := p.currentEntryRec()
	if !ok {
		return declarative.Reading{}
	}
	w, h := p.entryHost.Size()
	textW := max(8, w-4-labelW)
	bodyH := max(1, h-4)
	lines := entryLines(s, rec, textW)
	top := max(0, min(p.scroll, len(lines)-bodyH))
	shown := lines[top:]
	out := make([]declarative.Line, len(shown))
	for i, l := range shown {
		out[i] = declarative.Line{
			Key: strconv.Itoa(top + i),
			Values: func() []value.Field {
				var body []declarative.Word
				if l.lead != "" {
					body = append(body, declarative.Word{Text: l.lead + "  ", Tone: l.leadTone, Bold: true, Cut: true})
				}
				body = append(body, richToWords(s, l.text, l.tone)...)
				return []value.Field{
					declarative.Text("label", l.label),
					declarative.Words("body", body...),
				}
			},
		}
	}
	win := p.winOf(s)
	mark, word, stTone := win.lookTone(rec)
	foot := "enter or " + p.tryKey() + ": take me there"
	if win.newer(rec.StringProp("version")) {
		foot = win.updateHint(p.tryKey())
	} else if rec.StringProp("open") == "" {
		foot = "This change has no page of its own"
	}
	if len(lines) > bodyH {
		foot += " · J K scroll"
	}
	return declarative.Reading{
		Lines: out,
		Values: func() []value.Field {
			return []value.Field{
				declarative.Text("entryID", rec.ID),
				declarative.Text("stTone", stTone),
				declarative.Text("stBadge", " "+string(mark)+" "+strings.ToUpper(word)+" "),
				declarative.Text("verFeat", rec.StringProp("version")+" · "+rec.StringProp("feature")),
				declarative.Text("foot", foot),
			}
		},
	}
}

func richToWords(s page.Snapshot, text, baseTone string) []declarative.Word {
	if text == "" {
		return nil
	}
	if s != nil && !s.Flag("ui.changelog_rich_terms", true) {
		return []declarative.Word{{Text: render.StripRichMarkup(text), Tone: baseTone}}
	}
	spans := render.ParseRichText(text)
	out := make([]declarative.Word, len(spans))
	for i, sp := range spans {
		w := declarative.Word{Text: sp.Text, Tone: baseTone}
		switch sp.Kind {
		case render.RichTerm:
			w.Tone, w.Bold = "cyan", true
		case render.RichSetting:
			w.Tone, w.Bold = "violet", true
		case render.RichKey:
			w.Tone, w.Bold = "amber", true
		}
		out[i] = w
	}
	return out
}

// drawRich draws a text of the changelog for DrawAbout (used by onerelease).
func drawRich(c page.Canvas, s page.Snapshot, x, y, w int, text string, fg, bg vt.Color) {
	if s.Flag("ui.changelog_rich_terms", true) {
		c.Screen.DrawRichText(x, y, w, text, fg, bg, c.Palette)
		return
	}
	c.Screen.DrawTruncated(x, y, w, render.StripRichMarkup(text), fg, bg, 0)
}

// richWords cuts text at spaces, but never inside a [[Key Term]] or `code`: those stay whole.
func richWords(text string) []string {
	var out []string
	start, inCode, inTerm := -1, false, false
	for i, r := range text {
		switch {
		case r == '`' && !inTerm:
			inCode = !inCode
		case !inCode && strings.HasPrefix(text[i:], "[["):
			inTerm = true
		case !inCode && strings.HasPrefix(text[i:], "]]"):
			inTerm = false
		}
		if unicode.IsSpace(r) && !inCode && !inTerm {
			if start >= 0 {
				out = append(out, text[start:i])
				start = -1
			}
			continue
		}
		if start < 0 {
			start = i
		}
	}
	if start >= 0 {
		out = append(out, text[start:])
	}
	return out
}

// wrapRich breaks changelog text into lines of width cells without cutting a key term or code.
func wrapRich(text string, width int) []string {
	width = max(width, 8)
	var out []string
	for _, para := range strings.Split(text, "\n") {
		line, used := "", 0
		for _, word := range richWords(para) {
			n := utf8.RuneCountInString(render.StripRichMarkup(word))
			if used > 0 && used+1+n > width {
				out = append(out, line)
				line, used = "", 0
			}
			if used > 0 {
				line += " "
				used++
			}
			line += word
			used += n
		}
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}
