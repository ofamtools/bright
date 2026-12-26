package dispatch

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"bright/internal/domain"
	"bright/internal/store"
	"bright/internal/sysmon"
)

// systemAllowed is the file, next to the database, with the sources whose commands the owner
// said yes to. It is not in the record: whoever can write the record must not say yes to it.
const systemAllowed = "system-allowed.json"

func (s *systemDesk) isAllowed(src domain.SystemSource) bool {
	print := src.Fingerprint()
	if own, ok := store.BuiltinSystemSource(src.ID); ok && own.Fingerprint() == print {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readAllowed()[src.ID] == print
}

// readAllowed falls back to what this Bright heard itself. The caller holds the lock.
func (s *systemDesk) readAllowed() map[string]string {
	if s.allowFile != "" {
		if raw, err := os.ReadFile(s.allowFile); err == nil {
			var kept map[string]string
			if json.Unmarshal(raw, &kept) == nil && kept != nil {
				return kept
			}
		}
		return map[string]string{}
	}
	if s.allowed == nil {
		s.allowed = map[string]string{}
	}
	return s.allowed
}

func (s *systemDesk) allow(src domain.SystemSource) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := s.readAllowed()
	kept[src.ID] = src.Fingerprint()
	if s.allowFile == "" {
		return nil
	}
	raw, err := json.Marshal(kept)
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

// waitingSource reads the source of an ask again, so that the yes is about what is there now.
func (d *Dispatcher) waitingSource(ctx context.Context, row string) (domain.SystemSource, error) {
	id := strings.TrimPrefix(row, "source:")
	rec, err := d.store.Get(ctx, domain.Ref{Kind: domain.SystemSourceKind, ID: id})
	if err != nil {
		return domain.SystemSource{}, err
	}
	src := domain.ParseSystemSource(rec)
	if d.system.isAllowed(src) {
		return src, fmt.Errorf("the commands of %s are allowed already", src.Title)
	}
	return src, nil
}

func (d *Dispatcher) planAllow(ctx context.Context, ask domain.SystemAsk) (domain.SystemPlan, error) {
	src, err := d.waitingSource(ctx, ask.Row)
	if err != nil {
		return domain.SystemPlan{}, err
	}
	return sysmon.AllowPlan(src), nil
}

func (d *Dispatcher) doAllow(ctx context.Context, plan domain.SystemPlan) (domain.SystemDone, error) {
	src, err := d.waitingSource(ctx, plan.Ask.Row)
	if err != nil {
		return domain.SystemDone{}, err
	}
	if src.Fingerprint() != plan.Command {
		return domain.SystemDone{}, fmt.Errorf("%s was changed since the question, so nothing was allowed. Look again", src.Title)
	}
	if err := d.system.allow(src); err != nil {
		return domain.SystemDone{}, err
	}
	return domain.SystemDone{Text: src.Title + " may add its rows now"}, nil
}
