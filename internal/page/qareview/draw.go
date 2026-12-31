package qareview

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewRaw []byte

var (
	textField  = declarative.Text
	flagField  = declarative.Flag
	tonedField = declarative.Toned
	viewParts  = func() map[string]json.RawMessage {
		var parts map[string]json.RawMessage
		if err := json.Unmarshal(viewRaw, &parts); err != nil {
			panic("qareview view.json: " + err.Error())
		}
		return parts
	}()
)

type viewHosts struct {
	main, rail   *declarative.Host
	railRecs     []domain.Record
	selectedID   string
	areaW, areaH int
}

func (p *Page) ensureViews() *viewHosts {
	if p.views != nil {
		return p.views
	}
	noop := func(page.Intent, page.Snapshot) ([]page.Effect, bool) { return nil, true }
	vh := &viewHosts{}
	vh.main = declarative.New(declarative.Spec{
		View: viewParts["main"], Arrange: presenter.NewList, MinW: 30, MinH: 10,
		Read: p.readMain, Do: noop, Painters: map[string]declarative.Painter{"rail": p.drawRail},
	})
	vh.rail = declarative.New(declarative.Spec{
		View: viewParts["rail"], Arrange: presenter.NewList, HeadingLines: 1, Gap: 1,
		Read: p.readRail, Do: noop,
	})
	p.views = vh
	return vh
}

// Draw renders the QA Review screen via view.json and declarative hosts.
func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	vh := p.ensureViews()
	vh.areaW, vh.areaH = c.Area.W, c.Area.H
	vh.main.Draw(c, s)
}

func (p *Page) drawRail(at declarative.Place) {
	vh := p.ensureViews()
	vh.rail.Refresh(at.Snapshot)
	if vh.selectedID != "" {
		vh.rail.Focus(vh.selectedID)
	}
	sub := at.Canvas
	sub.Area = at.Rect
	vh.rail.Draw(sub, at.Snapshot)
}

func (p *Page) readRail(page.Snapshot) declarative.Reading {
	vh := p.ensureViews()
	lines := make([]declarative.Line, 0, len(vh.railRecs))
	for _, rec := range vh.railRecs {
		rec, cat := rec, strings.ToLower(strings.TrimSpace(rec.StringProp("category")))
		lbl, catTone := categoryLabel(cat)
		icon, _, stTone := statusMeta(rec.StringProp("status"))
		active := rec.ID == vh.selectedID
		lines = append(lines, declarative.Line{
			Key: rec.ID, Section: cat, Heading: true, Record: rec,
			Values: func() []value.Field {
				return []value.Field{
					tonedField("catLabel", strings.ToUpper(lbl), catTone), flagField("active", active),
					textField("itemID", rec.ID), tonedField("icon", icon, stTone), textField("title", rec.Title()),
				}
			},
		})
	}
	return declarative.Reading{Lines: lines}
}

func (p *Page) readMain(s page.Snapshot) declarative.Reading {
	vh, all, filtered := p.ensureViews(), p.allActive(s), p.items(s)
	cur, _, _, hasCur := p.current(s)
	vh.railRecs, vh.selectedID = filtered, cur.ID

	total, pending, approved, rejected, changes := len(all), 0, 0, 0, 0
	for _, r := range all {
		switch normalizeStatus(r.StringProp("status")) {
		case domain.QAReviewApproved:
			approved++
		case domain.QAReviewRejected:
			rejected++
		case domain.QAReviewNeedsChanges:
			changes++
		default:
			pending++
		}
	}

	areaW, areaH := cmp.Or(vh.areaW, p.w), cmp.Or(vh.areaH, p.h)
	showRail, railW, stageW := !page.UnifiedSideNav(s) && areaW >= 88, 0, areaW
	if showRail {
		railW = min(32, max(24, areaW/4))
		stageW = areaW - railW - 1
	}
	iw := max(20, stageW-4)
	showMetrics := areaH-4 >= 16 && iw >= 48

	var lines []declarative.Line
	if hasCur {
		cardsH := max(4, areaH-14)
		if showMetrics {
			cardsH = max(4, cardsH-4)
		}
		lines = buildSubCards(cur, max(16, iw-4), cardsH, p.detailScroll)
	}

	q, prog, emptyMsg := "", "", "No QA review items match this filter."
	if s != nil {
		q = strings.TrimSpace(s.Search())
	}
	if total > 0 {
		prog = fmt.Sprintf(" %d/%d approved (%d%%) ", approved, total, (approved*100)/total)
	}
	if len(all) == 0 {
		emptyMsg = "No QA review items yet — click New Item to add one."
	}

	statusNorm := normalizeStatus(cur.StringProp("status"))
	icon, stLbl, _ := statusMeta(statusNorm)
	catLbl, catTone := categoryLabel(cur.StringProp("category"))
	meta := "Target Action: " + cmp.Or(strings.TrimSpace(cur.StringProp("actionId")), "(no action linked)")
	if rev := strings.TrimSpace(cur.StringProp("reviewedAt")); rev != "" {
		meta += "   ·   Reviewed: " + rev
	}

	return declarative.Reading{
		Lines: lines,
		Values: func() []value.Field {
			return []value.Field{
				flagField("showRail", showRail), {Name: "railW", Value: value.IntOf(railW)},
				flagField("hasTotal", total > 0), textField("progress", prog),
				flagField("hasSearch", q != ""), textField("searchBadge", " / "+q+" "),
				flagField("showMetrics", showMetrics),
				textField("metricTotal", fmt.Sprintf("%d  TOTAL", total)),
				textField("metricPending", fmt.Sprintf("%d  PENDING", pending)),
				textField("metricApproved", fmt.Sprintf("%d  APPROVED", approved)),
				textField("metricRejected", fmt.Sprintf("%d  REJECTED / FIX", rejected+changes)),
				flagField("filterAll", p.statusFilter == ""),
				flagField("filterPending", p.statusFilter == domain.QAReviewPending),
				flagField("filterApproved", p.statusFilter == domain.QAReviewApproved),
				flagField("filterRejected", p.statusFilter == domain.QAReviewRejected),
				flagField("filterChanges", p.statusFilter == domain.QAReviewNeedsChanges),
				textField("chipAll", fmt.Sprintf(" All %d ", total)),
				textField("chipPending", fmt.Sprintf(" Pending %d ", pending)),
				textField("chipApproved", fmt.Sprintf(" Approved %d ", approved)),
				textField("chipRejected", fmt.Sprintf(" Rejected %d ", rejected)),
				textField("chipChanges", fmt.Sprintf(" Changes %d ", changes)),
				flagField("hasCur", hasCur), textField("emptyMsg", emptyMsg),
				flagField("stApproved", statusNorm == domain.QAReviewApproved),
				flagField("stRejected", statusNorm == domain.QAReviewRejected),
				flagField("stChanges", statusNorm == domain.QAReviewNeedsChanges),
				textField("statusBadge", " "+icon+" "+stLbl+" "), textField("curTitle", cur.Title()),
				tonedField("catBadge", " "+catLbl+" ", catTone), textField("meta", meta),
			}
		},
	}
}

func buildSubCards(rec domain.Record, bodyW, availH, skip int) []declarative.Line {
	wrapBlock := func(raw, empty string) []string {
		var out []string
		for _, para := range strings.Split(strings.TrimSpace(raw), "\n") {
			if para = strings.TrimSpace(para); para != "" {
				out = append(out, render.Wrap(para, bodyW)...)
			}
		}
		if len(out) == 0 {
			return []string{empty}
		}
		return out
	}
	specs := []struct {
		id, title, tone string
		lines           []string
	}{
		{"steps", "WHAT TO TEST", "cyan", wrapBlock(rec.StringProp("steps"), "No test steps written yet — select Edit to add checks.")},
		{"expected", "EXPECTED EXPERIENCE", "emerald", wrapBlock(rec.StringProp("expected"), "No expected outcome documented yet.")},
		{"notes", "REVIEWER NOTES", "amber", wrapBlock(rec.StringProp("notes"), "No reviewer notes yet — select Edit to record bugs or approval feedback.")},
	}
	var out []declarative.Line
	for rem := availH; len(specs) > 0 && rem >= 3; specs = specs[1:] {
		card, lines := specs[0], specs[0].lines
		if skip > 0 {
			if skip >= len(lines) {
				skip -= len(lines)
				continue
			}
			lines, skip = lines[skip:], 0
		}
		cardH := min(rem, len(lines)+2)
		title, tone, body := " "+card.title+" ", card.tone, strings.Join(lines[:min(len(lines), cardH-2)], "\n")
		out = append(out, declarative.Line{
			Key: card.id, Height: cardH + 1,
			Values: func() []value.Field {
				return []value.Field{tonedField("title", title, tone), textField("body", body), {Name: "cardH", Value: value.IntOf(cardH)}}
			},
		})
		rem -= cardH + 1
	}
	return out
}
