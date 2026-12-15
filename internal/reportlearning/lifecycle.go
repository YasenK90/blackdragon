package reportlearning

import (
	"time"

	"github.com/blackdragon/blackdragon/db"
)

// WithdrawSource retracts one source of a memory revision. The store records
// the withdrawal in place (the source row is kept) and, when no live source
// remains, suspends a candidate or validated revision and appends exactly one
// decision in the same transaction. It never widens an audience, never deletes
// history, and a second withdrawal of the same source is a no-op.
func (s *Service) WithdrawSource(sourceID int64, reason, actor string) error {
	_, _, err := s.store.WithdrawMemorySource(sourceID, reason, actor)
	return err
}

// ArchiveRevision archives one revision without losing anything. A pinned item
// is refused with db.ErrMemoryPinned and nothing changes; an already-archived
// revision is a no-op; otherwise the status changes to archived and one
// decision records the reason and actor. Sources and lineage stay untouched.
func (s *Service) ArchiveRevision(revisionID int64, reason, actor string) error {
	return s.store.ArchiveMemoryRevision(revisionID, reason, actor)
}

// ArchivalCandidates recommends revisions worth archiving: unpinned revisions
// without a live source, or candidates older than olderThan. The call is
// read-only; it archives nothing by itself.
func (s *Service) ArchivalCandidates(olderThan time.Time) ([]*db.MemoryRevision, error) {
	return s.store.ArchivalCandidates(olderThan)
}
