package app

import (
	"cmp"
	"context"
	"time"

	"ofam.dev/mabuchii/internal/app/contextusage"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/o-agentkit/transcript"
	"ofam.dev/o-tui/actionbar"
)

var appContextUsage = contextusage.NewTable[*App]()

func (a *App) stopAgentContextUsage() {
	if s := appContextUsage.Remove(a); s != nil {
		s.Close()
	}
}

func (a *App) contextSampler() *contextusage.Sampler {
	return appContextUsage.GetOrStart(a, func(s *contextusage.Sampler) {
		s.RunLoop(
			func() time.Duration {
				return time.Duration(a.ui.settingInt(domain.AgentContextPollSecSetting, 10)) * time.Second
			},
			func() bool { return a.ui.settingBool(domain.AgentContextUsageSetting, true) },
			a.pollAgentContextUsage,
		)
	})
}

func (a *App) pollAgentContextUsage(s *contextusage.Sampler) {
	var patch func(domain.Ref, map[string]any)
	if a.store != nil {
		patch = func(ref domain.Ref, props map[string]any) {
			_, _ = a.store.Patch(context.Background(), ref, props)
		}
	}
	var panes []domain.Record
	if a.mux != nil {
		live := a.mux.List()
		panes = make([]domain.Record, 0, len(live))
		for _, lp := range live {
			if !lp.Alive {
				continue
			}
			if rec, ok := a.recordFor(domain.Ref{Kind: "pane", ID: lp.ID}); ok {
				panes = append(panes, rec)
			}
		}
	} else {
		panes = a.lib.latestRecords("pane", 40)
	}
	s.PollPanes(panes, patch)
}

func (a *App) setAgentContextUsageForTest(paneID, title string, u transcript.ContextUsage) {
	a.contextSampler().Set(paneID, title, u)
}

func (a *App) contextUsageDetails(paneID string) (transcript.ContextUsage, string, bool) {
	if s := appContextUsage.Peek(a); s != nil {
		if sample, ok := s.Snapshot(paneID); ok {
			return sample.Usage, sample.Title, true
		}
	}
	if rec, ok := a.recordFor(domain.Ref{Kind: "pane", ID: paneID}); ok {
		if u, has := contextusage.RecordUsage(rec); has {
			return u, cmp.Or(rec.Title(), rec.ID), true
		}
	}
	return transcript.ContextUsage{}, "", false
}

// activeContextMeter selects the most relevant agent pane's live context-window usage
// for display on the bottom bar without doing any disk I/O during Draw.
func (a *App) activeContextMeter(facts domain.Facts) *actionbar.ContextMeter {
	if !a.ui.settingBool(domain.AgentContextUsageSetting, true) {
		return nil
	}
	attachedID, attached := a.ui.attachedTerminal()
	if !attached {
		attachedID = ""
	}
	sample, found := contextusage.SelectActive(
		a.contextSampler(),
		attachedID,
		facts,
		a.recordFor,
		nil, // never scan latestRecords("pane") per frame during Draw
	)
	if !found {
		return nil
	}
	return contextusage.BuildMeter(
		sample,
		a.ui.settingInt(domain.AgentContextWarnPctSetting, 60),
		a.ui.settingInt(domain.AgentContextCritPctSetting, 85),
	)
}
