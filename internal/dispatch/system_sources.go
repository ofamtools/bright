package dispatch

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/sysmon"
)

// systemAllowed is the file, next to the database, with the sources whose commands the owner
// said yes to. It is not in the record: whoever can write the record must not say yes to it.
const systemAllowed = "system-allowed.json"

// consents is every yes, by source. The caller gets its own copy.
func (s *systemDesk) consents() map[string]sysmon.Consent {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readAllowed()
}

// readAllowed falls back to what this Bright heard itself. The caller holds the lock.
func (s *systemDesk) readAllowed() map[string]sysmon.Consent {
	if s.allowFile == "" {
		return maps.Clone(s.allowed)
	}
	kept := map[string]sysmon.Consent{}
	if raw, err := os.ReadFile(s.allowFile); err != nil || json.Unmarshal(raw, &kept) != nil {
		return nil
	}
	return kept
}

// say keeps a yes, or takes it away when it is nil.
func (s *systemDesk) say(id string, yes *sysmon.Consent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := map[string]sysmon.Consent{}
	maps.Copy(kept, s.readAllowed())
	if delete(kept, id); yes != nil {
		kept[id] = *yes
	}
	if s.allowFile == "" {
		s.allowed = kept
		return nil
	}
	raw, err := json.MarshalIndent(kept, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.allowFile, raw, 0o600)
}

// systemFile is where a file next to the database goes, or "" for a database in memory.
func (d *Dispatcher) systemFile(name string) string {
	if d.store == nil {
		return ""
	}
	if db := d.store.Path(); db != "" && !strings.HasPrefix(db, ":") && !strings.HasPrefix(db, "file:") {
		return filepath.Join(filepath.Dir(db), name)
	}
	return ""
}

// systemTools splits the sources into those that may run and all that has to do with a yes.
func (d *Dispatcher) systemTools(ctx context.Context) (runs []domain.SystemSource, tools []sysmon.Tool, err error) {
	recs, err := d.store.List(ctx, domain.Query{Kind: domain.SystemSourceKind})
	if err != nil {
		return nil, nil, err
	}
	consents := d.system.consents()
	delete(consents, domain.HistoryStepsRow) // it has its own row
	for _, rec := range recs {
		src := domain.ParseSystemSource(rec)
		own, ok := store.BuiltinSystemSource(src.ID)
		t := sysmon.Tool{ID: src.ID, Record: true, Off: !src.Enabled, Now: sysmon.NewConsent(src, time.Now()), Own: ok && own.Fingerprint() == src.Fingerprint()}
		t.Yes, t.Said = consents[src.ID]
		delete(consents, src.ID)
		if t.Own || t.Allowed() {
			runs = append(runs, src)
		}
		if t.Said || !t.Own {
			tools = append(tools, t)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(consents)) {
		tools = append(tools, sysmon.Tool{ID: id, Yes: consents[id], Said: true})
	}
	return runs, tools, nil
}

// planConsent reads everything again, so that the answer is about what is there now.
func (d *Dispatcher) planConsent(ctx context.Context, ask domain.SystemAsk) (domain.SystemPlan, sysmon.Tool, error) {
	_, tools, err := d.systemTools(ctx)
	if err != nil {
		return domain.SystemPlan{}, sysmon.Tool{}, err
	}
	i := slices.IndexFunc(tools, func(t sysmon.Tool) bool { return domain.SystemToolRow+t.ID == ask.Row })
	if i < 0 {
		return domain.SystemPlan{}, sysmon.Tool{}, fmt.Errorf("%q is not a tool that needs your yes: system.list names them", ask.Row)
	}
	plan, err := tools[i].Plan(ask.Verb)
	return plan, tools[i], err
}

func (d *Dispatcher) doConsent(ctx context.Context, agreed domain.SystemPlan) (domain.SystemDone, error) {
	plan, tool, err := d.planConsent(ctx, agreed.Ask)
	if err != nil {
		return domain.SystemDone{}, err
	}
	if plan.Command != agreed.Command {
		return domain.SystemDone{}, fmt.Errorf("%s was changed since the question, so nothing was done. Look again", plan.Row.Name)
	}
	if plan.Ask.Verb == domain.SystemRevoke {
		return domain.SystemDone{Text: "Bright runs nothing of " + plan.Row.Name + " any more"}, d.system.say(tool.ID, nil)
	}
	return domain.SystemDone{Text: plan.Row.Name + " may add its rows now"}, d.system.say(tool.ID, &tool.Now)
}
