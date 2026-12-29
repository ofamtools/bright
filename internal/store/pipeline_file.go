package store

import (
	"context"
	"errors"

	"bright/internal/domain"
	"bright/internal/store/pipesync"
)

// PipelineFile is pipelines with their steps, queues, nouns and tags, as they stand in a file.
// Each field has the name that it has on the record.
type PipelineFile = pipesync.File

// FileRecord is a record as the file has it. Steps are the IDs of those of a pipeline, in order.
type FileRecord = pipesync.Record

func titleInFile(r FileRecord) string { return pipesync.Title(r) }

// ParsePipelineFile reads such a file, and says what is wrong with it.
func ParsePipelineFile(raw []byte) (PipelineFile, error) { return pipesync.Parse(raw) }

// StepsInFile are all steps that the file describes, by ID.
func StepsInFile(f PipelineFile) []domain.Record { return pipesync.Steps(f) }

// AddPipelineFile adds what is in the file and not in Bright, and updates unmodified
// records that already carry a matching sourceHash.
func (s *Store) AddPipelineFile(ctx context.Context, f PipelineFile) (added, kept []domain.Ref, err error) {
	rep, err := s.SyncPipelineFile(ctx, f, false)
	return rep.Added, rep.Kept, err
}

// SyncPipelineFile imports missing records and updates unmodified records from f.
// When sync is true, pre-existing unhashed records are also updated; hand-edited records are kept.
func (s *Store) SyncPipelineFile(ctx context.Context, f PipelineFile, sync bool) (pipesync.Report, error) {
	return pipesync.Sync(ctx, s.syncOps(), f, sync)
}

func (s *Store) addFileRecord(ctx context.Context, f PipelineFile, rec FileRecord, leaveOut func(domain.Ref) (bool, error)) ([]domain.Ref, error) {
	return pipesync.AddRecord(ctx, s.syncOps(), f, rec, leaveOut)
}

func (s *Store) syncOps() pipesync.StoreOps {
	return pipesync.StoreOps{
		Get:        s.Get,
		IsNotFound: func(err error) bool { return errors.Is(err, ErrNotFound) },
		Create:     s.Create,
		Patch:      s.Patch,
		Related:    s.Related,
		Relate:     s.Relate,
		Unrelate:   s.Unrelate,
	}
}

func (s *Store) has(ctx context.Context, ref domain.Ref) (bool, error) {
	_, err := s.Get(ctx, ref)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}
