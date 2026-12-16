// Package reportlearning turns human report feedback into candidate reporting
// memory. Phase 3 is deliberately offline: reflection is a manual library call,
// it never activates memory, and nothing here reads or writes production
// reporting. Suspicious content is quarantined rather than admitted.
package reportlearning

import (
	"log/slog"
	"time"

	"github.com/blackdragon/blackdragon/db"
)

// Store is the subset of the reporting-memory and feedback stores reflection,
// lifecycle maintenance and consolidation previews need. *db.DB implements it;
// tests use a fake.
type Store interface {
	ListTaskReportFeedback(taskID string) ([]*db.ReportFeedback, error)
	GetReportSnapshot(id int64) (*db.ReportSnapshot, error)
	ReportTaskAudience(taskID string) (*int64, error)
	SaveMemoryCandidate(in db.MemoryCandidateInput) (*db.MemoryCandidateResult, error)
	ListMemoryCandidates(companyID *int64) ([]*db.MemoryCandidate, error)
	SelectMemoryRevisions(companyID int64, locale string, sections []string, limit int) ([]*db.MemoryCandidate, error)
	WithdrawMemorySource(id int64, reason, actor string) (revisionID int64, suspended bool, err error)
	ArchiveMemoryRevision(id int64, reason, actor string) error
	ArchivalCandidates(olderThan time.Time) ([]*db.MemoryRevision, error)
}

// Service reflects task feedback into candidate reporting memory.
type Service struct {
	store  Store
	logger *slog.Logger
}

// New returns a Service backed by store that logs through slog.Default().
func New(store Store) *Service { return NewWithLogger(store, nil) }

// NewWithLogger is New with an explicit logger, so callers (and tests) can route
// the service's operational lines somewhere other than the process default. A
// nil logger means slog.Default().
func NewWithLogger(store Store, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{store: store, logger: logger}
}
