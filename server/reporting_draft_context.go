package server

// Owner draft context for the Phase 10 web review dashboard.
//
// The browser cannot compute the 64-hex reviewed asset digest, the current
// revision's content digest or the company's valid feedback ids by itself
// without manual SQL or handcrafted tokens. This read-only owner route returns
// exactly those server-derived values for one company and locale so the draft
// screen can start an evaluation through the normal API. It never approves,
// activates or writes anything, and never returns feedback free text.

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/blackdragon/blackdragon/db"
	"github.com/blackdragon/blackdragon/internal/reportlearning"
)

type reportingDraftAssetView struct {
	Path    string `json:"path"`
	Digest  string `json:"digest"`
	Size    int    `json:"size"`
	Content string `json:"content"`
}

type reportingDraftFeedbackView struct {
	ID         int64     `json:"id"`
	SnapshotID int64     `json:"snapshot_id"`
	Category   string    `json:"category"`
	Verdict    string    `json:"verdict"`
	CreatedAt  time.Time `json:"created_at"`
}

type reportingDraftParentView struct {
	RevisionID     int64  `json:"revision_id"`
	ContentDigest  string `json:"content_digest"`
	ProposalDigest string `json:"proposal_digest"`
}

func (s *Server) reportingDraftContext(w http.ResponseWriter, r *http.Request) {
	companyID, ok := reportingCompanyID(w, r)
	if !ok {
		return
	}
	if _, ok := s.requireReportingOwner(w, r, companyID); !ok {
		return
	}
	locale := strings.TrimSpace(r.URL.Query().Get("locale"))
	if locale == "" {
		locale = "en-US"
	}
	if !reportlearning.ValidProposalLocale(locale) {
		writeErr(w, 400, "locale is invalid")
		return
	}
	ctx := r.Context()
	pointer, err := s.reportingCurrentPointer(ctx, companyID)
	if err != nil {
		writeErr(w, 500, "cannot load current reporting pointer")
		return
	}
	current, err := s.m.pg.CurrentReportingProposal(ctx, companyID)
	if err != nil {
		writeErr(w, 500, "cannot load current reporting revision")
		return
	}
	var currentView any
	var parent *reportingDraftParentView
	rollback := map[string]any{}
	if pointer != nil {
		currentView = reportingProposalCurrentView(pointer)
	}
	if current != nil {
		parent = &reportingDraftParentView{
			RevisionID: current.ID, ContentDigest: current.ContentDigest, ProposalDigest: current.ProposalDigest,
		}
		rollback = map[string]any{"revision_id": current.ID, "content_digest": current.ContentDigest}
	} else {
		rollback = map[string]any{
			"revision_id":    0,
			"content_digest": s.reportingBaselineRollbackDigest(ctx, companyID),
			"release_ref":    "baseline",
		}
	}

	// Prefer the reviewed retained assets that the next approval will use as its
	// parent (the active revision's bundle, or the baseline bundle when at
	// baseline). Local files are the fallback only before any bundle exists.
	retained := map[string][]byte(nil)
	if current != nil {
		if bundle, berr := s.m.pg.GetReportingProposalBundle(ctx, companyID, current.ID); berr != nil {
			writeErr(w, 500, "cannot load retained reporting assets")
			return
		} else if bundle != nil {
			retained = reportingFilesMap(bundle.Files)
		}
	} else {
		if bundle, berr := s.m.pg.GetReportingBaselineBundle(ctx, companyID); berr != nil {
			writeErr(w, 500, "cannot load retained reporting assets")
			return
		} else if bundle != nil {
			retained = reportingFilesMap(bundle.Files)
		}
	}

	assets := []reportingDraftAssetView{}
	for _, name := range reportingSkeletonFilenames {
		rel := "skeleton/" + locale + "/" + name
		if body, ok := retained[rel]; ok {
			assets = append(assets, reportingDraftAssetView{
				Path: rel, Digest: reportingSHA256Hex(body), Size: len(body), Content: string(body),
			})
			continue
		}
		body, found, aerr := s.localReportingAsset(rel)
		if aerr != nil {
			writeErr(w, 500, "cannot read reporting assets")
			return
		}
		if !found {
			continue
		}
		assets = append(assets, reportingDraftAssetView{
			Path: rel, Digest: reportingSHA256Hex(body), Size: len(body), Content: string(body),
		})
	}

	feedback, err := s.reportingDraftFeedbackCandidates(ctx, companyID)
	if err != nil {
		writeErr(w, 500, "cannot load reporting feedback candidates")
		return
	}

	writeJSON(w, 200, map[string]any{
		"company_id":      companyID,
		"locale":          locale,
		"current":         currentView,
		"parent_revision": parent,
		"rollback_target": rollback,
		"assets":          assets,
		"feedback":        feedback,
	})
}

func (s *Server) reportingBaselineRollbackDigest(ctx context.Context, companyID int64) string {
	if baseline, err := s.m.pg.GetReportingBaselineBundle(ctx, companyID); err == nil && baseline != nil && baseline.ManifestDigest != "" {
		return baseline.ManifestDigest
	}
	return reportingSHA256Hex([]byte(fmt.Sprintf("reporting-baseline:%d", companyID)))
}

// reportingDraftFeedbackCandidates returns recent valid feedback ids whose
// task has exactly one operator-approved company scope equal to companyID.
// Reviewer free text is deliberately not selected.
func (s *Server) reportingDraftFeedbackCandidates(ctx context.Context, companyID int64) ([]reportingDraftFeedbackView, error) {
	rows, err := s.m.pg.QueryContext(ctx, `WITH single_scope AS (
			SELECT task_id, min(company_id) AS company_id
			FROM task_scope
			WHERE kind = 'company' AND company_id IS NOT NULL AND approved_by_operator = true
			GROUP BY task_id HAVING count(DISTINCT company_id) = 1
		)
		SELECT f.id, f.snapshot_id, f.category, f.verdict, f.created_at
		FROM report_feedback f
		JOIN report_snapshots s ON s.id = f.snapshot_id AND s.task_id = f.task_id
		JOIN single_scope ss ON ss.task_id::text = f.task_id
		WHERE ss.company_id = $1 AND f.task_id ~ '^[0-9]+$'
		ORDER BY f.created_at DESC, f.id DESC LIMIT 50`, companyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []reportingDraftFeedbackView{}
	for rows.Next() {
		var f reportingDraftFeedbackView
		if err := rows.Scan(&f.ID, &f.SnapshotID, &f.Category, &f.Verdict, &f.CreatedAt); err != nil {
			return nil, err
		}
		if !db.ValidFeedbackCategory(f.Category) || !db.ValidFeedbackCategoryFor(f.Category, f.Verdict) {
			continue
		}
		out = append(out, f)
	}
	return out, rows.Err()
}
