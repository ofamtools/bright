package store

import (
	"context"
	"errors"
	"os"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

const (
	// AutoVacuumUpgradeSetting controls whether background tidy upgrades legacy
	// auto_vacuum=NONE SQLite databases to INCREMENTAL via a one-time VACUUM when
	// reclaimable freelist space exceeds VacuumFreelistMBSetting.
	AutoVacuumUpgradeSetting = "store.auto_vacuum_upgrade"
	// VacuumFreelistMBSetting is the minimum reclaimable freelist size in MiB before
	// background tidy triggers a full VACUUM on a legacy auto_vacuum=NONE database.
	// Zero disables automatic full VACUUM.
	VacuumFreelistMBSetting = "store.vacuum_freelist_mb"

	defaultAutoVacuumUpgrade = true
	defaultVacuumFreelistMB  = 64
)

// DiskStats is an immutable snapshot of the SQLite store's on-disk footprint and page usage.
type DiskStats struct {
	Path          string
	DBBytes       int64
	WALBytes      int64
	SHMBytes      int64
	PageSize      int64
	PageCount     int64
	FreelistCount int64
	AutoVacuum    int // 0=none, 1=full, 2=incremental
	Measured      bool
}

// TotalBytes returns the combined size of the main database file plus WAL and SHM sidecars.
func (d DiskStats) TotalBytes() int64 { return d.DBBytes + d.WALBytes + d.SHMBytes }

// AllocatedBytes returns the SQLite page footprint (PageCount * PageSize).
func (d DiskStats) AllocatedBytes() int64 { return d.PageCount * d.PageSize }

// ReclaimableBytes returns the free-page bytes sitting in the SQLite freelist.
func (d DiskStats) ReclaimableBytes() int64 { return d.FreelistCount * d.PageSize }

// LiveBytes returns the allocated bytes currently holding live tables and indexes.
func (d DiskStats) LiveBytes() int64 {
	if live := (d.PageCount - d.FreelistCount) * d.PageSize; live > 0 {
		return live
	}
	return 0
}

// AutoVacuumName returns the human-readable SQLite auto_vacuum mode name.
func (d DiskStats) AutoVacuumName() string {
	switch d.AutoVacuum {
	case 1:
		return "full"
	case 2:
		return "incremental"
	default:
		return "none"
	}
}

// DiskStats reads the store's current file sizes and SQLite page statistics using the read pool.
// Call this off the UI render loop (for example from background probes or CLI commands).
func (s *Store) DiskStats(ctx context.Context) (DiskStats, error) {
	if s == nil {
		return DiskStats{}, ErrClosed
	}
	out := DiskStats{Path: s.path}
	if s.path != "" && s.path != ":memory:" && !strings.HasPrefix(s.path, "file:") {
		if info, err := os.Stat(s.path); err == nil {
			out.DBBytes = info.Size()
		}
		if info, err := os.Stat(s.path + "-wal"); err == nil {
			out.WALBytes = info.Size()
		}
		if info, err := os.Stat(s.path + "-shm"); err == nil {
			out.SHMBytes = info.Size()
		}
	}
	db, done, err := s.beginRead(ctx)
	if err != nil {
		return out, err
	}
	defer done()
	_ = db.QueryRowContext(ctx, `PRAGMA page_size`).Scan(&out.PageSize)
	_ = db.QueryRowContext(ctx, `PRAGMA page_count`).Scan(&out.PageCount)
	_ = db.QueryRowContext(ctx, `PRAGMA freelist_count`).Scan(&out.FreelistCount)
	_ = db.QueryRowContext(ctx, `PRAGMA auto_vacuum`).Scan(&out.AutoVacuum)
	if out.DBBytes == 0 && out.PageCount > 0 && out.PageSize > 0 {
		out.DBBytes = out.PageCount * out.PageSize
	}
	out.Measured = true
	return out, nil
}

// Compact switches a legacy auto_vacuum=NONE database to INCREMENTAL, reclaims all freelist pages
// via VACUUM, and truncates the WAL file.
func (s *Store) Compact(ctx context.Context) (before, after DiskStats, err error) {
	before, _ = s.DiskStats(ctx)
	if err := s.compactLocked(ctx); err != nil {
		return before, DiskStats{}, err
	}
	after, _ = s.DiskStats(ctx)
	return before, after, nil
}

func (s *Store) compactLocked(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	db, err := s.openDBLocked()
	if err != nil {
		return err
	}
	var av int
	if err := db.QueryRowContext(ctx, `PRAGMA auto_vacuum`).Scan(&av); err == nil && av != 2 {
		if _, err := db.ExecContext(ctx, `PRAGMA auto_vacuum=INCREMENTAL`); err != nil {
			return err
		}
	}
	if _, err := db.ExecContext(ctx, `VACUUM`); err != nil {
		return err
	}
	_, _ = db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
	return nil
}

// TidyVacuumIfNeeded reclaims accumulated freelist pages. For databases already in INCREMENTAL
// mode it runs bounded incremental_vacuum pieces; for legacy auto_vacuum=NONE databases with
// freelist space at or above store.vacuum_freelist_mb (and store.auto_vacuum_upgrade enabled),
// it performs a one-time Compact to reclaim space and enable incremental auto_vacuum.
func (s *Store) TidyVacuumIfNeeded(ctx context.Context) (compacted bool, err error) {
	if s == nil || s.path == "" || s.path == ":memory:" || strings.HasPrefix(s.path, "file:") {
		return false, nil
	}
	stats, err := s.DiskStats(ctx)
	if err != nil || !stats.Measured || stats.FreelistCount == 0 {
		return false, err
	}
	if stats.AutoVacuum == 2 {
		return false, s.releasePages(ctx)
	}
	upgradeOn, err := s.boolSetting(ctx, AutoVacuumUpgradeSetting, defaultAutoVacuumUpgrade)
	if err != nil || !upgradeOn {
		return false, err
	}
	minMB, err := s.numberSetting(ctx, VacuumFreelistMBSetting, defaultVacuumFreelistMB)
	if err != nil || minMB <= 0 {
		return false, err
	}
	if stats.ReclaimableBytes() < int64(minMB)*1024*1024 {
		return false, nil
	}
	if _, _, err := s.Compact(ctx); err != nil {
		return false, err
	}
	return true, nil
}

func (s *Store) boolSetting(ctx context.Context, id string, fallback bool) (bool, error) {
	rec, err := s.Get(ctx, domain.Ref{Kind: "setting", ID: id})
	if errors.Is(err, ErrNotFound) || err == nil && rec.Props["value"] == nil {
		return fallback, nil
	}
	return rec.BoolProp("value"), err
}
