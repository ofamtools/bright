package extpage

import (
	"cmp"
	"maps"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/extrpc"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/o-tui/value"
)

// The settings of the calls to a tool, and what counts where a setting is not loaded.
const (
	SettingAsync            = "extensions.async_rpc"
	SettingIdleTTL          = "extensions.idle_ttl_sec"
	SettingSearchDebounce   = "extensions.search_debounce_ms"
	defaultIdleTTLSec       = 300
	defaultSearchDebounceMS = 30
)

// inline says that the owner switched the calls in the background off.
func inline(s page.Snapshot) bool { return s != nil && !s.Flag(SettingAsync, true) }

func numberSetting(s page.Snapshot, id string, fallback int) int {
	if s != nil {
		if rec, ok := s.Record(domain.Ref{Kind: "setting", ID: id}); ok {
			return max(0, rec.IntProp("value"))
		}
	}
	return fallback
}

// bootstrapRPC asks for the spec. Its reply asks for the first rows.
func (p *Page) bootstrapRPC(s page.Snapshot) []page.Effect {
	p.asked, p.loading, p.reading, p.toTop = 0, true, false, false
	p.host.Refresh(s)
	p.worker.AskSpec()
	return p.collect(s)
}

// fetchWindow asks for rows. Those on the screen stay until the reply is there.
func (p *Page) fetchWindow(offset int, wait time.Duration) {
	if p.worker == nil || !p.worker.Alive() {
		return
	}
	p.asked, p.reading = offset, true
	p.worker.AskRead(extrpc.ReadParams{Viewport: value.Size{W: max(80, p.lastW), H: max(24, p.lastH)}, Offset: offset, Limit: p.windowLimit, Search: p.search.Text(), Sort: p.sortSpec}, wait)
}

// collect takes in the replies that are there. It never waits. An inline worker has the reply to a
// question at once, so the loop goes on until no reply asks for more.
func (p *Page) collect(s page.Snapshot) (fx []page.Effect) {
	for p.worker != nil {
		replies := p.worker.Replies()
		if len(replies) == 0 {
			break
		}
		for _, r := range replies {
			if p.worker != nil { // else the tool has quit
				fx = append(fx, p.takeReply(r, s)...)
			}
		}
	}
	return fx
}

func (p *Page) takeReply(r extrpc.Reply, s page.Snapshot) []page.Effect {
	switch r.Call {
	case extrpc.CallStart:
		return p.failLoading("Extension start failed: "+r.Err.Error(), s)
	case extrpc.CallSpec:
		if r.Err != nil {
			return p.failLoading("Extension spec failed: "+r.Err.Error(), s)
		}
		p.useSpec(r.Spec, s)
	case extrpc.CallRead:
		p.useRows(r.Read, r.Err, s)
	case extrpc.CallDo:
		if r.Err != nil {
			return p.fail("Extension action error: " + r.Err.Error())
		}
		return p.useAction(r.Action)
	}
	return nil
}

func (p *Page) failLoading(msg string, s page.Snapshot) []page.Effect {
	p.loading, p.reading = false, false
	p.host.Refresh(s)
	return p.fail(msg)
}

func (p *Page) useSpec(spec extrpc.PageSpec, s page.Snapshot) {
	p.spec, p.toolID, p.title = spec, cmp.Or(strings.TrimPrefix(spec.ID, "ext-"), p.toolID), cmp.Or(spec.Title, p.title)
	p.rebuildHost(spec.ViewRecord, spec.Arrange)
	p.host.Refresh(s)
	p.hydrateRemaps(s)
	p.worker.AskSync(extrpc.HostSyncMessage{Bindings: maps.Clone(p.remapped)})
	p.fetchWindow(0, 0)
	p.analyzeClashes(s)
}

func (p *Page) useRows(res extrpc.ReadResult, err error, s page.Snapshot) {
	p.loading, p.reading = false, false
	if err != nil {
		p.lastErr, p.asked = err.Error(), p.windowOffset
		p.host.Refresh(s)
		return
	}
	p.lastErr, p.result, p.rows, p.windowOffset, p.asked, p.totalRows, p.status = "", res, res.Rows, res.Offset, res.Offset, max(res.Total, len(res.Rows)), cmp.Or(res.Status, p.status)
	p.refilter(s)
	if p.toTop {
		p.host.Reset()
	}
	p.host.Refresh(s)
	if res.FocusedID != "" && !p.toTop {
		p.host.Focus(res.FocusedID)
	}
	if p.refocus != "" {
		p.host.Focus(p.refocus)
	}
	p.toTop, p.refocus = false, ""
}

func (p *Page) useAction(res extrpc.ActionResult) []page.Effect {
	if p.status = cmp.Or(res.Status, p.status); res.Dirty {
		p.fetchWindow(p.asked, 0)
	}
	out := translateEffects(res.Effects)
	if res.Status != "" && len(out) == 0 {
		out = append(out, page.Status{Text: res.Status})
	}
	if res.Quit {
		p.worker.Drop()
		p.worker = nil
		out = append(out, page.Back{})
	}
	return out
}
