package server

// Structured human feedback, Phase 2: accept a reviewer's assessment of one
// report without letting untrusted free text into the database.
//
// Two rules govern this file:
//   - free text is redacted before storage, never after ("sanitize then store");
//   - a request is validated against fixed vocabularies and size limits, and a
//     verdict that asserts a problem must say why.
//
// Nothing here consults or mutates report content, finding state or the
// verification gates.

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/blackdragon/blackdragon/db"
	"github.com/blackdragon/blackdragon/internal/privacy"
)

// placeholderCountRE matches the placeholders privacy's vault emits
// (e.g. URL_001, IP_PRIVATE_012). Counting them tells a reader how many values
// were replaced; the vault itself only replaces.
var placeholderCountRE = regexp.MustCompile(`\b(?:IP_PRIVATE|IP_PUBLIC|HOST_INTERNAL|DOMAIN|URL|EMAIL|PATH|USER|CRED)_[0-9]{3,}\b`)

// maxFeedbackText bounds one free-text field. Longer input is refused rather
// than truncated: a silent cut would store a sentence the reviewer did not
// write.
const maxFeedbackText = 4000

// feedbackRequest is the wire form of one feedback submission. Reviewer
// identity is NOT part of it — it comes from the session token, so a caller
// cannot claim to be someone else.
type feedbackRequest struct {
	SnapshotID    int64  `json:"snapshot_id"`
	Category      string `json:"category"`
	Verdict       string `json:"verdict"`
	Reason        string `json:"reason"`
	Correction    string `json:"correction"`
	Source        string `json:"-"` // fixed by the handler; never accepted from the body
	RedactedCount int    `json:"-"` // computed, never accepted from the body
}

// sanitizeFeedback replaces detectable sensitive values (URLs, emails, IPs,
// internal hosts) with deterministic placeholders and reports how many values it
// replaced. The placeholders are deliberately NOT rehydrated: stored feedback
// must not be a path back to a secret.
func sanitizeFeedback(text string) (string, int) {
	if strings.TrimSpace(text) == "" {
		return "", 0
	}
	v := privacy.NewVault(privacy.DefaultCategories)
	out := v.Tokenize(text)
	return out, len(placeholderCountRE.FindAllString(out, -1))
}

// redactProblemVerdicts are the verdicts that assert something is wrong with
// the report. They require a reason: an assertion with no explanation cannot be
// acted on and would later read as an unexplained accusation.
var redactProblemVerdicts = map[string]bool{"incorrect": true, "fail": true, "present": true}

// validateFeedbackInput trims, bounds, redacts and vocabulary-checks one
// submission. It returns the form the caller must store — already redacted, so
// the raw text cannot reach the database through a later mistake.
func validateFeedbackInput(in feedbackRequest) (feedbackRequest, error) {
	in.Category = strings.TrimSpace(in.Category)
	in.Verdict = strings.TrimSpace(in.Verdict)
	in.Reason = strings.TrimSpace(in.Reason)
	in.Correction = strings.TrimSpace(in.Correction)
	if in.SnapshotID <= 0 {
		return in, errors.New("feedback must name the snapshot it is about")
	}
	if !db.ValidFeedbackCategory(in.Category) {
		return in, errors.New("unknown feedback category")
	}
	if !db.ValidFeedbackCategoryFor(in.Category, in.Verdict) {
		return in, errors.New("verdict does not apply to this category")
	}
	// Provenance is not caller-asserted: this endpoint is the human UI, so the
	// source is fixed. A future operator import gets its own path and sets
	// db.FeedbackSourceImport there.
	in.Source = db.FeedbackSourceHuman
	if len(in.Reason) > maxFeedbackText || len(in.Correction) > maxFeedbackText {
		return in, errors.New("feedback text is too long")
	}
	if redactProblemVerdicts[in.Verdict] && in.Reason == "" {
		return in, errors.New("this verdict needs a reason")
	}

	var reasonN, correctionN int
	in.Reason, reasonN = sanitizeFeedback(in.Reason)
	in.Correction, correctionN = sanitizeFeedback(in.Correction)
	in.RedactedCount = reasonN + correctionN
	return in, nil
}

// ---------------------------------------------------------------------------
// HTTP endpoints
// ---------------------------------------------------------------------------

// POST /api/tasks/{id}/report/feedback
//
// The reviewer is the session token's subject; a body field cannot set it. The
// snapshot must belong to this task, so feedback can only be attached to a
// report the caller is looking at. Everything stored is the validated,
// redacted form.
func (s *Server) reportFeedbackPost(w http.ResponseWriter, r *http.Request) {
	reviewer := s.approver(r)
	if reviewer == "" {
		writeErr(w, 401, "Unauthorized")
		return
	}
	t := s.m.ResolveTask(r.PathValue("id"))
	if t == nil {
		writeErr(w, 404, "no such task")
		return
	}
	var req feedbackRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeErr(w, 400, "invalid JSON body")
		return
	}
	req, err := validateFeedbackInput(req)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	snap, err := s.m.pg.GetReportSnapshot(req.SnapshotID)
	if err != nil {
		writeErr(w, 500, "cannot load snapshot")
		return
	}
	if snap == nil || snap.TaskID != t.ID {
		// 404 for a snapshot of another task, so its existence is not
		// confirmed to a caller who may not know it.
		writeErr(w, 404, "no such snapshot for this task")
		return
	}
	id, err := s.m.pg.SaveReportFeedback(db.ReportFeedback{
		SnapshotID:    req.SnapshotID,
		TaskID:        t.ID,
		Reviewer:      reviewer,
		Source:        req.Source,
		Category:      req.Category,
		Verdict:       req.Verdict,
		Reason:        req.Reason,
		Correction:    req.Correction,
		RedactedCount: req.RedactedCount,
	})
	if err != nil {
		writeErr(w, 500, "cannot store feedback")
		return
	}
	writeJSON(w, 201, map[string]any{"id": id, "redacted": req.RedactedCount})
}

// GET /api/tasks/{id}/report/feedback?snapshot_id=
//
// Returns the task's feedback for one snapshot, or all of the task's feedback
// when no snapshot is named. Read-only and session-gated.
func (s *Server) reportFeedbackList(w http.ResponseWriter, r *http.Request) {
	if s.approver(r) == "" {
		writeErr(w, 401, "Unauthorized")
		return
	}
	t := s.m.ResolveTask(r.PathValue("id"))
	if t == nil {
		writeErr(w, 404, "no such task")
		return
	}
	var (
		list []*db.ReportFeedback
		err  error
	)
	if v := strings.TrimSpace(r.URL.Query().Get("snapshot_id")); v != "" {
		snapID, perr := strconv.ParseInt(v, 10, 64)
		if perr != nil || snapID <= 0 {
			writeErr(w, 400, "invalid snapshot_id")
			return
		}
		snap, gerr := s.m.pg.GetReportSnapshot(snapID)
		if gerr != nil {
			writeErr(w, 500, "cannot load snapshot")
			return
		}
		if snap == nil || snap.TaskID != t.ID {
			writeErr(w, 404, "no such snapshot for this task")
			return
		}
		list, err = s.m.pg.ListReportFeedback(snapID)
	} else {
		list, err = s.m.pg.ListTaskReportFeedback(t.ID)
	}
	if err != nil {
		writeErr(w, 500, "cannot load feedback")
		return
	}
	writeJSON(w, 200, map[string]any{"feedback": list})
}

// GET /api/tasks/{id}/report/review
//
// One screen's worth of data for the feedback UI: the task's reviewer feedback
// and its submission outcomes, in separate fields. Read-only and session-gated.
func (s *Server) reportReview(w http.ResponseWriter, r *http.Request) {
	if s.approver(r) == "" {
		writeErr(w, 401, "Unauthorized")
		return
	}
	t := s.m.ResolveTask(r.PathValue("id"))
	if t == nil {
		writeErr(w, 404, "no such task")
		return
	}
	out, err := s.reportSubmissionOutcomes(t.ID)
	if err != nil {
		writeErr(w, 500, "cannot load review data")
		return
	}
	writeJSON(w, 200, out)
}
