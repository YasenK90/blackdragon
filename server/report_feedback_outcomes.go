package server

// Task 4 of Phase 2: keep reviewer feedback on the far side of the trust
// boundary, and present it next to — never mixed with — submission outcomes.
//
// Feedback is written by a human and stored redacted. It is NOT an input to any
// generated report, and nothing in the renderer reads it: that is what makes it
// safe to store free text from a reviewer at all. Submission outcomes come from
// the findings' own report stage (submitted / accepted / rejected / duplicate),
// which says something about the program's decision, not about writing quality.

import (
	"github.com/blackdragon/blackdragon/db"
)

// submissionOutcome is one finding's program-decision stage, reported apart from
// reviewer feedback. It deliberately carries no reviewer verdict field: a
// program accepting a submission is not an assessment of the report's wording.
type submissionOutcome struct {
	FindingID       int64  `json:"finding_id"`
	ReportState     string `json:"report_state"`     // none|submitted|accepted|rejected|duplicate
	ReviewerVerdict string `json:"reviewer_verdict"` // always empty: reserved so a future merge is a visible change
}

// reportSubmissionOutcomes returns the task's reviewer feedback and its
// submission outcomes as two separate fields. The split is the point: a client
// that renders one cannot accidentally present the other as a verdict on the
// text.
func (s *Server) reportSubmissionOutcomes(taskID string) (map[string]any, error) {
	feedback, err := s.m.pg.ListTaskReportFeedback(taskID)
	if err != nil {
		return nil, err
	}
	// Findings carry the report stage; the list query is enough (it returns
	// ReportState without the detailed report body).
	// The filter already limits the rows to this task; nil/other task ids in the
	// result are rows the filter could not attribute and are skipped.
	var outcomes []submissionOutcome
	if _, perr := parseTaskID(taskID); perr == nil {
		fs, _, lerr := s.m.pg.ListFindingsPage(db.FindingFilter{TaskID: taskID}, 1, 1000)
		if lerr != nil {
			return nil, lerr
		}
		for _, f := range fs {
			state := f.ReportState
			if state == "" {
				state = db.FindingReportNone
			}
			outcomes = append(outcomes, submissionOutcome{FindingID: f.ID, ReportState: state})
		}
	}
	return map[string]any{
		"feedback":            feedback,
		"submission_outcomes": outcomes,
	}, nil
}
