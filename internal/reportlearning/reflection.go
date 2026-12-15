package reportlearning

import (
	"sort"
	"strings"

	"github.com/blackdragon/blackdragon/db"
)

// ReflectResult counts one reflection pass. Candidates is the number of
// feedback rows that produced a save attempt; Created is the number of attempts
// that created an item or revision (so re-running the same task reports
// Created == 0); Skipped is the number of rows that were not candidates.
type ReflectResult struct {
	Candidates int
	Created    int
	Skipped    int
}

// ReflectTask turns problem-asserting feedback for taskID into candidate
// reporting memory. It is deterministic: rows are processed oldest first by id,
// so revision numbering does not depend on the feedback query's order. Only
// feedback asserting a problem yields a candidate, and an unavailable audience
// is stored quarantined rather than widened.
func (s *Service) ReflectTask(taskID string) (ReflectResult, error) {
	var result ReflectResult

	rows, err := s.store.ListTaskReportFeedback(taskID)
	if err != nil {
		return result, err
	}
	// The store returns newest first; ascending id makes revision numbering
	// reproducible across runs and databases.
	ordered := make([]*db.ReportFeedback, len(rows))
	copy(ordered, rows)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].ID < ordered[j].ID })

	audience, err := s.store.ReportTaskAudience(taskID)
	if err != nil {
		return result, err
	}

	locales := map[int64]string{}
	for _, f := range ordered {
		if !problemAsserting(f.Category, f.Verdict) {
			result.Skipped++
			continue
		}

		content := strings.TrimSpace(f.Correction)
		if content == "" {
			content = strings.TrimSpace(f.Reason)
		}
		if content == "" {
			result.Skipped++
			continue
		}

		normalized, digest := NormalizeContent(content)
		if normalized == "" {
			result.Skipped++
			continue
		}

		section := SectionForCategory(f.Category)
		if section == "" {
			result.Skipped++
			continue
		}

		status, reason := Assess(content, f.RedactedCount)
		// An unavailable audience is never widened to global memory. Force the
		// candidate into quarantine even when the content itself is clean.
		if audience == nil {
			status = db.MemoryStatusQuarantined
			if reason == "" {
				reason = "ambiguous_audience"
			}
		}

		result.Candidates++
		saved, err := s.store.SaveMemoryCandidate(db.MemoryCandidateInput{
			Category:        f.Category,
			Section:         section,
			Locale:          s.snapshotLocale(locales, f.SnapshotID),
			CompanyID:       audience,
			Content:         normalized,
			ContentDigest:   digest,
			Status:          status,
			AdmissionReason: reason,
			CreatedBy:       "reflection",
			FeedbackIDs:     []int64{f.ID},
		})
		if err != nil {
			return result, err
		}
		if saved != nil && (saved.CreatedItem || saved.CreatedRevision) {
			result.Created++
		}
	}
	return result, nil
}

// problemAsserting reports whether this category/verdict pair asserts that the
// report is wrong or deficient. Everything else (passing verdicts, uncertain,
// unknown, ratings 3-5) is not a correction.
func problemAsserting(category, verdict string) bool {
	switch category {
	case db.FeedbackCategoryAccuracy:
		return verdict == "incorrect"
	case db.FeedbackCategoryCompliance:
		return verdict == "fail"
	case db.FeedbackCategorySensitive:
		return verdict == "present"
	case db.FeedbackCategoryClarity, db.FeedbackCategoryCompleteness, db.FeedbackCategoryEvidence,
		db.FeedbackCategoryRemediation, db.FeedbackCategoryPresentation:
		return verdict == "1" || verdict == "2"
	}
	return false
}

// snapshotLocale returns the locale of snapshotID, cached per snapshot for the
// duration of one reflection. A missing or unreadable snapshot is not fatal:
// its locale is simply empty.
func (s *Service) snapshotLocale(cache map[int64]string, snapshotID int64) string {
	if locale, ok := cache[snapshotID]; ok {
		return locale
	}
	locale := ""
	if snap, err := s.store.GetReportSnapshot(snapshotID); err == nil && snap != nil {
		locale = snap.Locale
	}
	cache[snapshotID] = locale
	return locale
}
