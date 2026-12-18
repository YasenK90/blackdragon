package server

// Phase 9 retained reporting assets and trusted release review.
//
// Approval captures an immutable baseline bundle and a revision bundle from
// the server-side skill files and the declarative proposal changes, binds the
// trusted Git revision/review and evaluator inputs in a canonical manifest, and
// links the revision bundle to the proposal inside the decision transaction.
// Rollback verifies the retained target (or the baseline) before atomically
// moving/removing the pointer and recording explicit restore state. Generation
// verifies retained manifests again; explicit restores use the retained bytes,
// while ordinary generation falls back safely on local drift.

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/blackdragon/blackdragon/db"
	"github.com/blackdragon/blackdragon/internal/reportlearning"
	"github.com/blackdragon/blackdragon/internal/reportlearning/evaluation"
	"github.com/blackdragon/blackdragon/report"
)

type reportingReleaseResolver func(ctx context.Context) (gitRevision, reviewDigest string, err error)

const (
	reportingReleaseGitEnv    = "BLACKDRAGON_REPORTING_GIT_REVISION"
	reportingReleaseReviewEnv = "BLACKDRAGON_REPORTING_REVIEW_DIGEST"
	maxReportingGitRevision   = 256
)

// reportingRubricSource is the server's current report rubric. Production uses
// evaluation.DefaultRubric; tests may temporarily swap it to prove rubric
// drift blocks approval/rollback/generation.
var reportingRubricSource = func() evaluation.Rubric { return evaluation.DefaultRubric }

func currentReportingRubric() evaluation.Rubric { return reportingRubricSource() }

func currentReportingRubricRevision() string {
	r := currentReportingRubric()
	return r.Revision + "@sha256:" + r.Digest()
}

func reportingSHA256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func validReportingHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// resolveReportingRelease resolves the Git revision and trusted review digest
// from server-owned configuration or the Git repository itself. Client input
// is never consulted.
func (s *Server) resolveReportingRelease(ctx context.Context) (string, string, error) {
	if s != nil && s.reportingRelease != nil {
		rev, review, err := s.reportingRelease(ctx)
		rev, review = strings.TrimSpace(rev), strings.TrimSpace(review)
		if err != nil {
			return "", "", err
		}
		if rev == "" || len(rev) > maxReportingGitRevision || strings.ContainsAny(rev, "\r\n\t") || !validReportingHex64(review) {
			return "", "", errors.New("reporting release resolver returned invalid revision/review")
		}
		return rev, review, nil
	}
	envRev := strings.TrimSpace(os.Getenv(reportingReleaseGitEnv))
	envReview := strings.TrimSpace(os.Getenv(reportingReleaseReviewEnv))
	if envRev != "" || envReview != "" {
		if envRev == "" || len(envRev) > maxReportingGitRevision || strings.ContainsAny(envRev, "\r\n\t") || !validReportingHex64(envReview) {
			return "", "", errors.New("reporting release environment binding is incomplete or invalid")
		}
		return envRev, envReview, nil
	}
	var dirs []string
	if s != nil && strings.TrimSpace(s.skillDir) != "" {
		dirs = append(dirs, s.skillDir)
	}
	dirs = append(dirs, ".")
	for _, dir := range dirs {
		revOut, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "HEAD").Output()
		if err != nil {
			continue
		}
		treeOut, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "HEAD^{tree}").Output()
		if err != nil {
			continue
		}
		rev := strings.TrimSpace(string(revOut))
		tree := strings.TrimSpace(string(treeOut))
		if rev == "" || len(rev) > maxReportingGitRevision || strings.ContainsAny(rev, "\r\n\t") || tree == "" {
			continue
		}
		review := reportingSHA256Hex([]byte("reporting-git-review-v1\n" + rev + "\n" + tree))
		return rev, review, nil
	}
	return "", "", errors.New("trusted reporting release review is unavailable")
}

func (s *Server) recordReportingIntegrity(ctx context.Context, companyID, bundleID, proposalID int64, reason, detail, actor string) {
	if s == nil || s.m == nil || s.m.pg == nil || companyID <= 0 {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	_ = db.RecordReportingIntegrityEvent(context.WithoutCancel(ctx), s.m.pg, companyID, bundleID, proposalID, reason, detail, actor)
}

func reportingSafeRelativeAssetPath(p string) bool {
	if p == "" || strings.TrimSpace(p) != p || strings.HasPrefix(p, "/") || strings.ContainsAny(p, "\\\x00\r\n\t") {
		return false
	}
	if filepath.ToSlash(filepath.Clean(filepath.FromSlash(p))) != p || strings.HasPrefix(p, "..") {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

func reportingNormalizedAssetTarget(target string) string {
	rel := strings.TrimSpace(target)
	lower := strings.ToLower(rel)
	switch {
	case strings.HasPrefix(lower, "skills/report-generation/"):
		rel = rel[len("skills/report-generation/"):]
	case strings.HasPrefix(lower, "report-generation/"):
		rel = rel[len("report-generation/"):]
	}
	return rel
}

var reportingSkeletonFilenames = []string{"methodology.json", "tools.json", "standards.json", "checklist.json", "personnel.json"}

func (s *Server) localReportingAsset(rel string) ([]byte, bool, error) {
	if s == nil || strings.TrimSpace(s.skillDir) == "" {
		return nil, false, nil
	}
	if !reportingSafeRelativeAssetPath(rel) {
		return nil, false, fmt.Errorf("invalid reporting asset path %q", rel)
	}
	path := filepath.Join(s.skillDir, "report-generation", filepath.FromSlash(rel))
	body, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("read reporting asset %q: %w", rel, err)
	}
	return body, true, nil
}

func sortedStringKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func lookupReviewedDigest(prop *reportlearning.Proposal, target, rel string) (string, bool) {
	if v, ok := prop.ReviewedAssetDigests[target]; ok {
		return v, true
	}
	if v, ok := prop.ReviewedAssetDigests[rel]; ok {
		return v, true
	}
	for _, k := range sortedStringKeys(prop.ReviewedAssetDigests) {
		if reportingNormalizedAssetTarget(k) == rel {
			return prop.ReviewedAssetDigests[k], true
		}
	}
	return "", false
}

func reportingFilesMap(files []db.ReportingAssetFile) map[string][]byte {
	out := make(map[string][]byte, len(files))
	for _, f := range files {
		out[f.Path] = append([]byte(nil), f.Content...)
	}
	return out
}

func reportingFilesFromMap(files map[string][]byte) []db.ReportingAssetFile {
	keys := make([]string, 0, len(files))
	for k := range files {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]db.ReportingAssetFile, 0, len(keys))
	for _, k := range keys {
		content := append([]byte(nil), files[k]...)
		out = append(out, db.ReportingAssetFile{Path: k, Digest: reportingSHA256Hex(content), Content: content})
	}
	return out
}

func reportingAssetRefs(files []db.ReportingAssetFile) []db.ReportingAssetRef {
	out := make([]db.ReportingAssetRef, 0, len(files))
	for _, f := range files {
		out = append(out, db.ReportingAssetRef{Path: f.Path, Digest: f.Digest, Size: len(f.Content)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

func reportingUniqueSorted(vals []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, v := range vals {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

// reportingBaselineFiles captures the original baseline reviewed assets for a
// proposal: every existing skeleton file for the proposal locales plus any
// declarative virtual change file's Before bytes. Reviewed skeleton digests
// and Before text are verified against the actual local bytes.
func (s *Server) reportingBaselineFiles(prop *reportlearning.Proposal) (map[string][]byte, error) {
	if prop == nil {
		return nil, fmt.Errorf("reporting assets: proposal required")
	}
	files := map[string][]byte{}
	for _, locale := range reportingUniqueSorted(prop.Locales) {
		for _, name := range reportingSkeletonFilenames {
			rel := "skeleton/" + locale + "/" + name
			body, ok, err := s.localReportingAsset(rel)
			if err != nil {
				return nil, err
			}
			if ok {
				files[rel] = body
			}
		}
	}
	for _, ch := range prop.Changes {
		rel := reportingNormalizedAssetTarget(ch.Target)
		if !reportingSafeRelativeAssetPath(rel) {
			return nil, fmt.Errorf("reporting assets: invalid target %q", ch.Target)
		}
		if body, ok := files[rel]; ok {
			if ch.Before != string(body) {
				return nil, fmt.Errorf("reporting assets: change %q before text does not match the reviewed baseline file", rel)
			}
			digest, has := lookupReviewedDigest(prop, ch.Target, rel)
			if !has || digest != reportingSHA256Hex(body) {
				return nil, fmt.Errorf("reporting assets: reviewed digest for %q does not match the baseline file", rel)
			}
		} else if strings.HasPrefix(rel, "skeleton/") {
			return nil, fmt.Errorf("reporting assets: reviewed skeleton file %q is missing", rel)
		} else {
			files[rel] = []byte(ch.Before)
		}
	}
	for _, key := range sortedStringKeys(prop.ReviewedAssetDigests) {
		rel := reportingNormalizedAssetTarget(key)
		if !reportingSafeRelativeAssetPath(rel) {
			return nil, fmt.Errorf("reporting assets: invalid reviewed asset path %q", key)
		}
		if _, ok := files[rel]; ok {
			if strings.HasPrefix(rel, "skeleton/") && prop.ReviewedAssetDigests[key] != reportingSHA256Hex(files[rel]) {
				return nil, fmt.Errorf("reporting assets: reviewed digest for %q does not match the baseline file", rel)
			}
			continue
		}
		body, ok, err := s.localReportingAsset(rel)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, fmt.Errorf("reporting assets: reviewed asset %q bytes are unavailable", key)
		}
		files[rel] = body
		if strings.HasPrefix(rel, "skeleton/") && prop.ReviewedAssetDigests[key] != reportingSHA256Hex(body) {
			return nil, fmt.Errorf("reporting assets: reviewed digest for %q does not match the baseline file", rel)
		}
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("reporting assets: no reviewed assets were captured")
	}
	return files, nil
}

// reportingCandidateFiles derives the revision's resulting asset bytes from
// its parent bundle bytes plus the declarative changes. Skeleton changes must
// match the parent content and reviewed digest and parse under the renderer's
// acceptance rules. Virtual declarative files retain their After bytes.
func (s *Server) reportingCandidateFiles(prop *reportlearning.Proposal, parentFiles map[string][]byte) (map[string][]byte, error) {
	if prop == nil {
		return nil, fmt.Errorf("reporting assets: proposal required")
	}
	candidate := make(map[string][]byte, len(parentFiles)+len(prop.Changes))
	for k, v := range parentFiles {
		candidate[k] = append([]byte(nil), v...)
	}
	for _, ch := range prop.Changes {
		rel := reportingNormalizedAssetTarget(ch.Target)
		if !reportingSafeRelativeAssetPath(rel) {
			return nil, fmt.Errorf("reporting assets: invalid target %q", ch.Target)
		}
		if strings.HasPrefix(rel, "skeleton/") {
			parent, ok := parentFiles[rel]
			if !ok {
				return nil, fmt.Errorf("reporting assets: parent bundle has no reviewed file %q", rel)
			}
			if ch.Before != string(parent) {
				return nil, fmt.Errorf("reporting assets: change %q before text does not match the parent revision asset", rel)
			}
			digest, has := lookupReviewedDigest(prop, ch.Target, rel)
			if !has || digest != reportingSHA256Hex(parent) {
				return nil, fmt.Errorf("reporting assets: reviewed digest for %q does not match the parent revision asset", rel)
			}
			after := []byte(ch.After)
			if err := report.ValidateSkeletonPresentationFile(rel, after); err != nil {
				return nil, err
			}
			candidate[rel] = after
		} else {
			candidate[rel] = []byte(ch.After)
		}
	}
	for _, key := range sortedStringKeys(prop.ReviewedAssetDigests) {
		rel := reportingNormalizedAssetTarget(key)
		if strings.HasPrefix(rel, "skeleton/") {
			parent, ok := parentFiles[rel]
			if !ok {
				return nil, fmt.Errorf("reporting assets: parent bundle is missing reviewed file %q", rel)
			}
			if prop.ReviewedAssetDigests[key] != reportingSHA256Hex(parent) {
				return nil, fmt.Errorf("reporting assets: reviewed digest for %q does not match the parent revision asset", rel)
			}
		}
	}
	if len(candidate) == 0 {
		return nil, fmt.Errorf("reporting assets: no candidate assets were captured")
	}
	return candidate, nil
}

type reportingEvaluationInputs struct {
	Record         *db.EvaluationRecord
	Evidence       *db.EvaluationEvidence
	Run            *db.EvaluationRun
	EvidenceDigest string
	ControlsDigest string
}

func loadReportingEvaluationInputs(ctx context.Context, q db.ReportingAssetQuerier, companyID, evaluationID int64) (*reportingEvaluationInputs, error) {
	rec, err := loadReportingEvaluationRecord(ctx, q, companyID, evaluationID)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		return nil, fmt.Errorf("%w: evaluation %d", ErrReportingProposalUnknownSource, evaluationID)
	}
	ev, err := db.LoadEvaluationEvidenceQuery(ctx, q, companyID, evaluationID)
	if err != nil {
		return nil, err
	}
	if ev == nil {
		return nil, fmt.Errorf("%w: evaluation %d evidence", ErrReportingProposalNotEligible, evaluationID)
	}
	rawEv, err := json.Marshal(ev)
	if err != nil {
		return nil, err
	}
	rawControls, err := json.Marshal(ev.Controls)
	if err != nil {
		return nil, err
	}
	in := &reportingEvaluationInputs{
		Record: rec, Evidence: ev,
		EvidenceDigest: reportingSHA256Hex(rawEv),
		ControlsDigest: reportingSHA256Hex(rawControls),
	}
	run, err := db.LookupEvaluationRunByCandidateEvaluation(ctx, q, companyID, evaluationID)
	if err != nil {
		return nil, err
	}
	in.Run = run
	return in, nil
}

func reportingManifestLocalesAndFormats(prop *reportlearning.Proposal) ([]string, []string) {
	return reportingUniqueSorted(prop.Locales), reportingUniqueSorted(prop.Formats)
}

// ensureReportingProposalBundleTx creates or verifies the immutable baseline
// and revision asset bundles for an approval. It runs inside the decision
// transaction; the proposal must still be pending.
func (s *Server) ensureReportingProposalBundleTx(ctx context.Context, tx *sql.Tx, companyID int64, proposal *db.ReportingProposal, prop *reportlearning.Proposal, actor string) error {
	existing, err := db.LoadReportingProposalBundle(ctx, tx, companyID, proposal.ID)
	if err != nil {
		return err
	}
	if existing != nil {
		return s.verifyReportingAssetBundleMatches(ctx, tx, companyID, proposal, prop, existing)
	}
	inputs, err := loadReportingEvaluationInputs(ctx, tx, companyID, proposal.EvaluationID)
	if err != nil {
		return err
	}
	gitRev, reviewDigest, err := s.resolveReportingRelease(ctx)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrReportingProposalNotEligible, err)
	}
	locales, formats := reportingManifestLocalesAndFormats(prop)

	var parent *db.ReportingAssetBundle
	var parentProposalID int64
	if proposal.RollbackRevisionID > 0 {
		parent, err = db.LoadReportingProposalBundle(ctx, tx, companyID, proposal.RollbackRevisionID)
		if err != nil {
			return err
		}
		if parent == nil {
			return fmt.Errorf("%w: parent revision %d has no retained asset bundle", db.ErrReportingAssetIntegrity, proposal.RollbackRevisionID)
		}
		parentProposalID = proposal.RollbackRevisionID
		if err := s.verifyReportingAssetBundleParentChain(ctx, tx, companyID, parent); err != nil {
			return err
		}
	} else {
		parent, err = db.LoadReportingBaselineBundle(ctx, tx, companyID)
		if err != nil {
			return err
		}
		if parent == nil {
			baselineFiles, berr := s.reportingBaselineFiles(prop)
			if berr != nil {
				return fmt.Errorf("%w: %v", ErrReportingProposalNotEligible, berr)
			}
			files := reportingFilesFromMap(baselineFiles)
			manifest := db.ReportingAssetManifest{
				SchemaVersion:   db.ReportingAssetManifestSchemaVersion,
				CompanyID:       companyID,
				Kind:            db.ReportingAssetKindBaseline,
				GitRevision:     gitRev,
				GitReviewDigest: reviewDigest,
				Locales:         locales,
				Formats:         formats,
				Assets:          reportingAssetRefs(files),
				CreatedBy:       actor,
			}
			parent, err = db.SaveReportingAssetBundleTx(ctx, tx, manifest, files)
			if err != nil {
				return err
			}
		} else if err := s.verifyReportingAssetBundleBaseline(ctx, tx, companyID, parent); err != nil {
			return err
		}
	}
	if parent.CompanyID != companyID {
		return fmt.Errorf("%w: parent bundle belongs to another company", db.ErrReportingAssetIntegrity)
	}
	parentFiles := reportingFilesMap(parent.Files)
	candidateFiles, err := s.reportingCandidateFiles(prop, parentFiles)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrReportingProposalNotEligible, err)
	}
	files := reportingFilesFromMap(candidateFiles)
	var runID int64
	var inputID string
	if inputs.Run != nil {
		runID = inputs.Run.ID
		inputID = inputs.Run.EvaluationInputID
	}
	manifest := db.ReportingAssetManifest{
		SchemaVersion:            db.ReportingAssetManifestSchemaVersion,
		CompanyID:                companyID,
		Kind:                     db.ReportingAssetKindRevision,
		ProposalID:               proposal.ID,
		ParentProposalID:         parentProposalID,
		ParentBundleID:           parent.ID,
		ParentBundleDigest:       parent.ManifestDigest,
		ProposalDigest:           proposal.ProposalDigest,
		ContentDigest:            proposal.ContentDigest,
		GitRevision:              gitRev,
		GitReviewDigest:          reviewDigest,
		EvaluationID:             inputs.Record.ID,
		EvaluationRunID:          runID,
		EvaluationInputID:        inputID,
		EvaluationContentDigest:  inputs.Record.ContentDigest,
		EvaluationEvidenceDigest: inputs.EvidenceDigest,
		RubricRevision:           inputs.Record.RubricRevision,
		RubricHash:               inputs.Evidence.RubricHash,
		CorpusID:                 inputs.Evidence.Corpus.ID,
		CorpusDigest:             inputs.Evidence.Corpus.Digest,
		ControlsDigest:           inputs.ControlsDigest,
		Locales:                  locales,
		Formats:                  formats,
		Assets:                   reportingAssetRefs(files),
		CreatedBy:                actor,
	}
	bundle, err := db.SaveReportingAssetBundleTx(ctx, tx, manifest, files)
	if err != nil {
		return err
	}
	if err := db.AttachReportingProposalBundleTx(ctx, tx, companyID, proposal.ID, bundle.ID); err != nil {
		return err
	}
	return nil
}

func (s *Server) verifyReportingAssetBundleBaseline(ctx context.Context, q db.ReportingAssetQuerier, companyID int64, b *db.ReportingAssetBundle) error {
	if b == nil || b.CompanyID != companyID || b.Manifest.Kind != db.ReportingAssetKindBaseline || b.Manifest.CompanyID != companyID {
		return fmt.Errorf("%w: bundle is not a baseline for company %d", db.ErrReportingAssetIntegrity, companyID)
	}
	if b.ParentBundleID != nil || b.ProposalID != nil || b.Manifest.ParentBundleID != 0 || b.Manifest.ProposalID != 0 {
		return fmt.Errorf("%w: baseline bundle has unexpected parent/proposal", db.ErrReportingAssetIntegrity)
	}
	return nil
}

func (s *Server) verifyReportingAssetBundleParentChain(ctx context.Context, q db.ReportingAssetQuerier, companyID int64, b *db.ReportingAssetBundle) error {
	if b == nil || b.CompanyID != companyID || b.Manifest.CompanyID != companyID {
		return fmt.Errorf("%w: bundle belongs to another company", db.ErrReportingAssetIntegrity)
	}
	if b.Manifest.ParentBundleID <= 0 {
		return nil
	}
	parent, err := db.LoadReportingAssetBundle(ctx, q, companyID, b.Manifest.ParentBundleID)
	if err != nil {
		return err
	}
	if parent == nil {
		return fmt.Errorf("%w: parent bundle %d is missing", db.ErrReportingAssetIntegrity, b.Manifest.ParentBundleID)
	}
	if parent.ManifestDigest != b.Manifest.ParentBundleDigest {
		return fmt.Errorf("%w: parent bundle digest mismatch", db.ErrReportingAssetIntegrity)
	}
	if b.Manifest.ParentProposalID == 0 {
		return s.verifyReportingAssetBundleBaseline(ctx, q, companyID, parent)
	}
	if parent.Manifest.Kind != db.ReportingAssetKindRevision || parent.Manifest.ProposalID != b.Manifest.ParentProposalID {
		return fmt.Errorf("%w: parent bundle is not the named revision", db.ErrReportingAssetIntegrity)
	}
	return nil
}

// verifyReportingAssetBundleMatches checks a stored revision bundle against its
// proposal, evaluator evidence, current rubric, parent chain and expected
// candidate file bytes.
func (s *Server) verifyReportingAssetBundleMatches(ctx context.Context, q db.ReportingAssetQuerier, companyID int64, proposal *db.ReportingProposal, prop *reportlearning.Proposal, b *db.ReportingAssetBundle) error {
	if b == nil {
		return fmt.Errorf("%w: bundle is missing", db.ErrReportingAssetIntegrity)
	}
	m := b.Manifest
	if b.CompanyID != companyID || m.CompanyID != companyID || m.Kind != db.ReportingAssetKindRevision ||
		b.ProposalID == nil || *b.ProposalID != proposal.ID || m.ProposalID != proposal.ID ||
		m.ProposalDigest != proposal.ProposalDigest || m.ContentDigest != proposal.ContentDigest {
		return fmt.Errorf("%w: bundle %d does not bind proposal %d", db.ErrReportingAssetIntegrity, b.ID, proposal.ID)
	}
	if m.EvaluationID != proposal.EvaluationID || m.RubricRevision != prop.Evaluation.RubricRevision ||
		m.RubricRevision != currentReportingRubricRevision() {
		return fmt.Errorf("%w: bundle %d evaluator/rubric binding mismatch", db.ErrReportingAssetIntegrity, b.ID)
	}
	inputs, err := loadReportingEvaluationInputs(ctx, q, companyID, proposal.EvaluationID)
	if err != nil {
		return fmt.Errorf("%w: %v", db.ErrReportingAssetIntegrity, err)
	}
	if m.EvaluationContentDigest != inputs.Record.ContentDigest || m.EvaluationEvidenceDigest != inputs.EvidenceDigest ||
		m.RubricHash != inputs.Evidence.RubricHash || m.CorpusID != inputs.Evidence.Corpus.ID ||
		m.CorpusDigest != inputs.Evidence.Corpus.Digest || m.ControlsDigest != inputs.ControlsDigest {
		return fmt.Errorf("%w: bundle %d evidence binding mismatch", db.ErrReportingAssetIntegrity, b.ID)
	}
	if m.EvaluationRunID != 0 {
		if inputs.Run == nil || inputs.Run.ID != m.EvaluationRunID || inputs.Run.EvaluationInputID != m.EvaluationInputID {
			return fmt.Errorf("%w: bundle %d evaluation run binding mismatch", db.ErrReportingAssetIntegrity, b.ID)
		}
	}
	if err := s.verifyReportingAssetBundleParentChain(ctx, q, companyID, b); err != nil {
		return err
	}
	parent, err := db.LoadReportingAssetBundle(ctx, q, companyID, m.ParentBundleID)
	if err != nil {
		return err
	}
	if parent == nil {
		return fmt.Errorf("%w: parent bundle %d is missing", db.ErrReportingAssetIntegrity, m.ParentBundleID)
	}
	if m.ParentProposalID == 0 {
		if err := s.verifyReportingAssetBundleBaseline(ctx, q, companyID, parent); err != nil {
			return err
		}
	} else if parent.Manifest.Kind != db.ReportingAssetKindRevision || parent.Manifest.ProposalID != m.ParentProposalID {
		return fmt.Errorf("%w: parent bundle is not the named revision", db.ErrReportingAssetIntegrity)
	}
	expectedMap, err := s.reportingCandidateFiles(prop, reportingFilesMap(parent.Files))
	if err != nil {
		return fmt.Errorf("%w: %v", db.ErrReportingAssetIntegrity, err)
	}
	expectedFiles := reportingFilesFromMap(expectedMap)
	if err := verifyReportingAssetFilesEqual(expectedFiles, b.Files); err != nil {
		return err
	}
	return nil
}

func verifyReportingAssetFilesEqual(expected []db.ReportingAssetFile, got []db.ReportingAssetFile) error {
	if len(expected) != len(got) {
		return fmt.Errorf("%w: retained file count %d, expected %d", db.ErrReportingAssetIntegrity, len(got), len(expected))
	}
	byPath := make(map[string]db.ReportingAssetFile, len(got))
	for _, f := range got {
		byPath[f.Path] = f
	}
	for _, e := range expected {
		g, ok := byPath[e.Path]
		if !ok || g.Digest != e.Digest || string(g.Content) != string(e.Content) {
			return fmt.Errorf("%w: retained file %q does not match the reviewed revision", db.ErrReportingAssetIntegrity, e.Path)
		}
		delete(byPath, e.Path)
	}
	if len(byPath) != 0 {
		return fmt.Errorf("%w: retained bundle has unexpected files", db.ErrReportingAssetIntegrity)
	}
	return nil
}

// verifyRollbackTargetBundleTx requires an approved revision rollback target to
// have a complete retained bundle matching its proposal (legacy revisions
// without bundles are refused for rollback).
func (s *Server) verifyRollbackTargetBundleTx(ctx context.Context, tx *sql.Tx, companyID int64, target *db.ReportingProposal, prop *reportlearning.Proposal) error {
	b, err := db.LoadReportingProposalBundle(ctx, tx, companyID, target.ID)
	if err != nil {
		return err
	}
	if b == nil {
		return fmt.Errorf("%w: rollback target %d has no retained asset bundle", db.ErrReportingAssetIntegrity, target.ID)
	}
	return s.verifyReportingAssetBundleMatches(ctx, tx, companyID, target, prop, b)
}

// verifyBaselineRollbackTx verifies the active revision may be rolled back to
// the retained initial baseline and that the baseline bundle is intact.
func (s *Server) verifyBaselineRollbackTx(ctx context.Context, tx *sql.Tx, companyID int64, active *db.ReportingProposal, activeProp *reportlearning.Proposal) error {
	if active == nil {
		return fmt.Errorf("%w: no active revision", db.ErrReportingProposalRollbackUnavailable)
	}
	if active.RollbackRevisionID != 0 {
		return fmt.Errorf("%w: active revision %d is not based on baseline", db.ErrReportingProposalRollbackUnavailable, active.ID)
	}
	activeBundle, err := db.LoadReportingProposalBundle(ctx, tx, companyID, active.ID)
	if err != nil {
		return err
	}
	if activeBundle == nil {
		return fmt.Errorf("%w: active revision %d has no retained asset bundle", db.ErrReportingAssetIntegrity, active.ID)
	}
	if err := s.verifyReportingAssetBundleMatches(ctx, tx, companyID, active, activeProp, activeBundle); err != nil {
		return err
	}
	baseline, err := db.LoadReportingBaselineBundle(ctx, tx, companyID)
	if err != nil {
		return err
	}
	if baseline == nil {
		return fmt.Errorf("%w: retained baseline bundle is missing", db.ErrReportingAssetIntegrity)
	}
	if err := s.verifyReportingAssetBundleBaseline(ctx, tx, companyID, baseline); err != nil {
		return err
	}
	if activeBundle.Manifest.ParentBundleID != baseline.ID || activeBundle.Manifest.ParentBundleDigest != baseline.ManifestDigest {
		return fmt.Errorf("%w: active revision bundle does not name the retained baseline", db.ErrReportingAssetIntegrity)
	}
	return nil
}

// verifyReportingProposalAssetBundle verifies a proposal's retained bundle when
// one is linked. Legacy proposals without a bundle are accepted here; rollback
// explicitly requires a bundle.
func (s *Server) verifyReportingProposalAssetBundle(ctx context.Context, q db.ReportingAssetQuerier, companyID int64, p *db.ReportingProposal, prop *reportlearning.Proposal) error {
	b, err := db.LoadReportingProposalBundle(ctx, q, companyID, p.ID)
	if err != nil {
		return err
	}
	if b == nil {
		return nil
	}
	return s.verifyReportingAssetBundleMatches(ctx, q, companyID, p, prop, b)
}

// reportingProposalImprovementEvidence verifies a Phase 8 run-backed evaluation
// still has its persisted baseline/candidate comparison evidence and that the
// candidate did not regress any paired criterion. Legacy evaluations have no
// run and are checked by the Phase 6 rules only.
func reportingProposalImprovementEvidence(ctx context.Context, q db.ReportingAssetQuerier, companyID int64, p *db.ReportingProposal, prop *reportlearning.Proposal) error {
	run, err := db.LookupEvaluationRunByCandidateEvaluation(ctx, q, companyID, p.EvaluationID)
	if err != nil {
		return err
	}
	if run == nil {
		return nil
	}
	if run.Status != db.EvaluationRunStatusScored || run.ContentDigest != prop.ContentDigest ||
		run.RubricRevision != prop.Evaluation.RubricRevision || run.CandidateEvaluationID == nil ||
		*run.CandidateEvaluationID != p.EvaluationID || run.BaselineEvaluationID == nil {
		return fmt.Errorf("%w: evaluation run %d is not eligible improvement evidence", ErrReportingProposalNotEligible, run.ID)
	}
	if prop.Evaluation.BaselineEvalID > 0 && prop.Evaluation.BaselineEvalID != *run.BaselineEvaluationID {
		return fmt.Errorf("%w: proposal baseline evaluation disagrees with run %d", ErrReportingProposalNotEligible, run.ID)
	}
	if !validReportingHex64(run.EvaluationInputID) || !validReportingHex64(run.BaselineOutputDigest) ||
		!validReportingHex64(run.CandidateOutputDigest) {
		return fmt.Errorf("%w: evaluation run %d pairing identity is incomplete", ErrReportingProposalNotEligible, run.ID)
	}
	rows, err := q.QueryContext(ctx, `SELECT cases_total, baseline_passed, candidate_passed, evaluation_input_id,
		baseline_output_digest, candidate_output_digest
		FROM reporting_evaluation_comparisons
		WHERE baseline_evaluation_id=$1 AND candidate_evaluation_id=$2`, *run.BaselineEvaluationID, p.EvaluationID)
	if err != nil {
		return fmt.Errorf("%w: evaluation comparison evidence: %v", ErrReportingProposalNotEligible, err)
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var total, basePassed, candPassed int
		var inputID, baseDigest, candDigest string
		if err := rows.Scan(&total, &basePassed, &candPassed, &inputID, &baseDigest, &candDigest); err != nil {
			return err
		}
		count++
		if total <= 0 || basePassed < 0 || candPassed < 0 || basePassed > total || candPassed > total {
			return fmt.Errorf("%w: evaluation comparison has invalid denominator", ErrReportingProposalNotEligible)
		}
		if inputID != run.EvaluationInputID || baseDigest != run.BaselineOutputDigest || candDigest != run.CandidateOutputDigest {
			return fmt.Errorf("%w: evaluation comparison pairing disagrees with run %d", ErrReportingProposalNotEligible, run.ID)
		}
		if candPassed < basePassed {
			return fmt.Errorf("%w: candidate regressed a paired criterion in run %d", ErrReportingProposalNotEligible, run.ID)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if count == 0 {
		return fmt.Errorf("%w: evaluation run %d has no persisted comparison evidence", ErrReportingProposalNotEligible, run.ID)
	}
	return nil
}

func (s *Server) recordReportingDecisionIntegrity(ctx context.Context, companyID int64, p *db.ReportingProposal, err error, actor string) {
	if err == nil || !errors.Is(err, db.ErrReportingAssetIntegrity) {
		return
	}
	var pid int64
	if p != nil {
		pid = p.ID
	}
	s.recordReportingIntegrity(ctx, companyID, 0, pid, "decision_integrity_blocked", err.Error(), actor)
}

// reportingBaselineRollback restores the company's retained initial baseline.
func (s *Server) reportingBaselineRollback(w http.ResponseWriter, r *http.Request) {
	companyID, ok := reportingCompanyID(w, r)
	if !ok {
		return
	}
	owner, ok := s.requireReportingOwner(w, r, companyID)
	if !ok {
		return
	}
	s.reportingBaselineRollbackForOwner(w, r, companyID, owner)
}

func (s *Server) reportingBaselineRollbackForOwner(w http.ResponseWriter, r *http.Request, companyID int64, owner *db.ReportingOwner) {
	req, err := decodeReportingDecisionRequest(w, r)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if req.ExpectedCurrentID <= 0 {
		writeErr(w, 400, "expected_current_id is required for a baseline restore")
		return
	}
	eligibility := func(ctx context.Context, tx *sql.Tx, active *db.ReportingProposal, current *db.ReportingProposalCurrent) error {
		if _, err := RecheckReportingOwnerTx(ctx, tx, companyID, owner.UserID); err != nil {
			return err
		}
		prop, err := verifyReportingProposal(ctx, tx, active)
		if err != nil {
			s.recordReportingDecisionIntegrity(ctx, companyID, active, err, owner.Username)
			return err
		}
		if err := reportingProposalImprovementEvidence(ctx, tx, companyID, active, prop); err != nil {
			s.recordReportingDecisionIntegrity(ctx, companyID, active, err, owner.Username)
			return err
		}
		if err := s.verifyBaselineRollbackTx(ctx, tx, companyID, active, prop); err != nil {
			s.recordReportingDecisionIntegrity(ctx, companyID, active, err, owner.Username)
			return err
		}
		return nil
	}
	dec, err := s.m.pg.RollbackReportingProposalToBaseline(r.Context(), companyID, reportingOwnerCaller(owner),
		db.ReportingProposalDecisionRequest{
			ExpectedCurrentID:     req.ExpectedCurrentID,
			ExpectedCurrentDigest: req.ExpectedCurrentDigest,
			Reason:                req.Reason,
		}, eligibility)
	if err != nil {
		s.auditReportingDenial(r, reportingProposalErrorReason(err))
		s.writeReportingProposalError(w, err)
		return
	}
	current, err := s.reportingCurrentPointer(r.Context(), companyID)
	if err != nil {
		s.writeReportingProposalError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{
		"decision": map[string]any{
			"id":                     dec.ID,
			"company_id":             dec.CompanyID,
			"action":                 "rollback_baseline",
			"previous_proposal_id":   dec.PreviousProposalID,
			"baseline_bundle_id":     dec.BaselineBundleID,
			"baseline_bundle_digest": dec.BaselineBundleDigest,
			"decided_by":             dec.DecidedBy,
			"reason":                 dec.Reason,
			"created_at":             dec.CreatedAt,
		},
		"current": reportingProposalCurrentView(current),
	})
}
