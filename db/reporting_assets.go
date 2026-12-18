package db

// Immutable reporting asset bundles (migration 0048, Phase 9).
//
// A bundle stores frozen reviewed reporting asset bytes plus a canonical JSON
// manifest that binds the company, kind/proposal/parent, Git revision and
// trusted review digest, evaluation id/content/evidence digest, rubric
// revision/hash, corpus/controls digests, locales, formats and every asset
// hash/byte size. Both the manifest text and the asset file rows are immutable
// after insert; the store verifies digests and file/manifest agreement on every
// load. Unreferenced bundles may be pruned by the protected cleanup method, but
// any bundle referenced by a proposal, restore state, or as a parent is never
// deleted.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
	"strings"
	"time"
)

const (
	ReportingAssetManifestSchemaVersion = 1
	ReportingAssetKindBaseline          = "baseline"
	ReportingAssetKindRevision          = "revision"
	maxReportingAssetManifestBytes      = 16 << 20
	maxReportingAssetFileBytes          = 8 << 20
)

var (
	ErrReportingAssetInvalid   = errors.New("reporting asset bundle: invalid")
	ErrReportingAssetIntegrity = errors.New("reporting asset bundle: integrity check failed")
	ErrReportingAssetConflict  = errors.New("reporting asset bundle: conflicting immutable content")
)

// ReportingAssetRef is one manifest entry. Size is the exact byte length of the
// retained content.
type ReportingAssetRef struct {
	Path   string `json:"path"`
	Digest string `json:"digest"`
	Size   int    `json:"size"`
}

// ReportingAssetManifest is the canonical frozen manifest for one bundle.
type ReportingAssetManifest struct {
	SchemaVersion            int                 `json:"schema_version"`
	CompanyID                int64               `json:"company_id"`
	Kind                     string              `json:"kind"`
	ProposalID               int64               `json:"proposal_id,omitempty"`
	ParentProposalID         int64               `json:"parent_proposal_id,omitempty"`
	ParentBundleID           int64               `json:"parent_bundle_id,omitempty"`
	ParentBundleDigest       string              `json:"parent_bundle_digest,omitempty"`
	ProposalDigest           string              `json:"proposal_digest,omitempty"`
	ContentDigest            string              `json:"content_digest,omitempty"`
	GitRevision              string              `json:"git_revision"`
	GitReviewDigest          string              `json:"git_review_digest"`
	EvaluationID             int64               `json:"evaluation_id,omitempty"`
	EvaluationRunID          int64               `json:"evaluation_run_id,omitempty"`
	EvaluationInputID        string              `json:"evaluation_input_id,omitempty"`
	EvaluationContentDigest  string              `json:"evaluation_content_digest,omitempty"`
	EvaluationEvidenceDigest string              `json:"evaluation_evidence_digest,omitempty"`
	RubricRevision           string              `json:"rubric_revision,omitempty"`
	RubricHash               string              `json:"rubric_hash,omitempty"`
	CorpusID                 string              `json:"corpus_id,omitempty"`
	CorpusDigest             string              `json:"corpus_digest,omitempty"`
	ControlsDigest           string              `json:"controls_digest,omitempty"`
	Locales                  []string            `json:"locales"`
	Formats                  []string            `json:"formats"`
	Assets                   []ReportingAssetRef `json:"assets"`
	CreatedBy                string              `json:"created_by"`
}

// ReportingAssetFile is the retained content for one manifest asset.
type ReportingAssetFile struct {
	Path    string
	Digest  string
	Content []byte
}

// ReportingAssetBundle is a verified loaded bundle with its files.
type ReportingAssetBundle struct {
	ID             int64
	CompanyID      int64
	Kind           string
	ProposalID     *int64
	ParentBundleID *int64
	ManifestDigest string
	ManifestJSON   []byte
	Manifest       ReportingAssetManifest
	Files          []ReportingAssetFile
	CreatedBy      string
	CreatedAt      time.Time
}

// ReportingIntegrityEvent is one append-only integrity observation.
type ReportingIntegrityEvent struct {
	ID         int64
	CompanyID  int64
	BundleID   int64
	ProposalID int64
	ReasonCode string
	Detail     string
	CreatedBy  string
	CreatedAt  time.Time
}

func validReportingAssetPath(p string) bool {
	if p == "" || strings.TrimSpace(p) != p || strings.ContainsAny(p, "\\\x00\r\n\t") || strings.HasPrefix(p, "/") {
		return false
	}
	if path.Clean(p) != p || strings.HasPrefix(p, "..") {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

func validReportingDigest(s string) bool {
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

func sha256HexReporting(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// ValidateReportingAssetManifest checks every structural and binding invariant
// of a manifest before it is canonicalized or stored.
func ValidateReportingAssetManifest(m ReportingAssetManifest) error {
	if m.SchemaVersion != ReportingAssetManifestSchemaVersion {
		return fmt.Errorf("%w: schema version %d", ErrReportingAssetInvalid, m.SchemaVersion)
	}
	if m.CompanyID <= 0 {
		return fmt.Errorf("%w: company id must be positive", ErrReportingAssetInvalid)
	}
	if strings.TrimSpace(m.GitRevision) == "" || len(m.GitRevision) > 256 || strings.ContainsAny(m.GitRevision, "\r\n\t") {
		return fmt.Errorf("%w: git revision is required and bounded", ErrReportingAssetInvalid)
	}
	if !validReportingDigest(m.GitReviewDigest) {
		return fmt.Errorf("%w: git review digest must be 64 lowercase hex", ErrReportingAssetInvalid)
	}
	if strings.TrimSpace(m.CreatedBy) == "" {
		return fmt.Errorf("%w: created_by is required", ErrReportingAssetInvalid)
	}
	if len(m.Locales) == 0 || len(m.Formats) == 0 {
		return fmt.Errorf("%w: at least one locale and format are required", ErrReportingAssetInvalid)
	}
	for _, v := range append(append([]string(nil), m.Locales...), m.Formats...) {
		if strings.TrimSpace(v) == "" || strings.ContainsAny(v, "\r\n\t") {
			return fmt.Errorf("%w: locale/format must be non-empty", ErrReportingAssetInvalid)
		}
	}
	if len(m.Assets) == 0 {
		return fmt.Errorf("%w: at least one retained asset is required", ErrReportingAssetInvalid)
	}
	seen := make(map[string]bool, len(m.Assets))
	for _, a := range m.Assets {
		if !validReportingAssetPath(a.Path) {
			return fmt.Errorf("%w: invalid asset path %q", ErrReportingAssetInvalid, a.Path)
		}
		if seen[a.Path] {
			return fmt.Errorf("%w: duplicate asset path %q", ErrReportingAssetInvalid, a.Path)
		}
		seen[a.Path] = true
		if !validReportingDigest(a.Digest) {
			return fmt.Errorf("%w: asset %q digest must be 64 lowercase hex", ErrReportingAssetInvalid, a.Path)
		}
		if a.Size < 0 || a.Size > maxReportingAssetFileBytes {
			return fmt.Errorf("%w: asset %q size is invalid", ErrReportingAssetInvalid, a.Path)
		}
	}
	switch m.Kind {
	case ReportingAssetKindBaseline:
		if m.ProposalID != 0 || m.ParentBundleID != 0 || m.ParentProposalID != 0 || m.ParentBundleDigest != "" {
			return fmt.Errorf("%w: baseline manifest carries revision parent fields", ErrReportingAssetInvalid)
		}
	case ReportingAssetKindRevision:
		if m.ProposalID <= 0 || !validReportingDigest(m.ProposalDigest) || !validReportingDigest(m.ContentDigest) {
			return fmt.Errorf("%w: revision manifest requires proposal and content identities", ErrReportingAssetInvalid)
		}
		if m.ParentBundleID <= 0 || !validReportingDigest(m.ParentBundleDigest) {
			return fmt.Errorf("%w: revision manifest requires a parent bundle identity", ErrReportingAssetInvalid)
		}
		if m.EvaluationID <= 0 || !validReportingDigest(m.EvaluationContentDigest) || !validReportingDigest(m.EvaluationEvidenceDigest) {
			return fmt.Errorf("%w: revision manifest requires evaluator inputs", ErrReportingAssetInvalid)
		}
		if m.EvaluationRunID < 0 || (m.EvaluationRunID > 0 && !validReportingDigest(m.EvaluationInputID)) {
			return fmt.Errorf("%w: revision manifest run binding is invalid", ErrReportingAssetInvalid)
		}
		if strings.TrimSpace(m.RubricRevision) == "" || !validReportingDigest(m.RubricHash) {
			return fmt.Errorf("%w: revision manifest requires rubric identity", ErrReportingAssetInvalid)
		}
		if strings.TrimSpace(m.CorpusID) == "" || !validReportingDigest(m.CorpusDigest) || !validReportingDigest(m.ControlsDigest) {
			return fmt.Errorf("%w: revision manifest requires corpus/control bindings", ErrReportingAssetInvalid)
		}
	default:
		return fmt.Errorf("%w: unknown bundle kind %q", ErrReportingAssetInvalid, m.Kind)
	}
	return nil
}

// CanonicalReportingAssetManifest returns deterministic canonical JSON bytes
// (formats, locales and assets sorted) and their SHA-256 digest.
func CanonicalReportingAssetManifest(m ReportingAssetManifest) ([]byte, string, error) {
	c := m
	c.Locales = append([]string(nil), m.Locales...)
	c.Formats = append([]string(nil), m.Formats...)
	sort.Strings(c.Locales)
	sort.Strings(c.Formats)
	c.Assets = append([]ReportingAssetRef(nil), m.Assets...)
	sort.Slice(c.Assets, func(i, j int) bool { return c.Assets[i].Path < c.Assets[j].Path })
	if err := ValidateReportingAssetManifest(c); err != nil {
		return nil, "", err
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return nil, "", fmt.Errorf("%w: encode manifest: %v", ErrReportingAssetInvalid, err)
	}
	if len(raw) > maxReportingAssetManifestBytes {
		return nil, "", fmt.Errorf("%w: manifest is too large", ErrReportingAssetInvalid)
	}
	return raw, sha256HexReporting(raw), nil
}

func decodeReportingAssetManifest(raw []byte) (ReportingAssetManifest, error) {
	var m ReportingAssetManifest
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return m, fmt.Errorf("%w: decode manifest: %v", ErrReportingAssetIntegrity, err)
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return m, fmt.Errorf("%w: trailing data after manifest", ErrReportingAssetIntegrity)
	}
	if err := ValidateReportingAssetManifest(m); err != nil {
		return m, fmt.Errorf("%w: %v", ErrReportingAssetIntegrity, err)
	}
	return m, nil
}

func verifyReportingAssetFiles(m ReportingAssetManifest, files []ReportingAssetFile) error {
	if len(files) != len(m.Assets) {
		return fmt.Errorf("%w: manifest lists %d assets, store has %d files", ErrReportingAssetIntegrity, len(m.Assets), len(files))
	}
	byPath := make(map[string]ReportingAssetFile, len(files))
	for _, f := range files {
		if _, dup := byPath[f.Path]; dup {
			return fmt.Errorf("%w: duplicate stored file %q", ErrReportingAssetIntegrity, f.Path)
		}
		if f.Digest != sha256HexReporting(f.Content) {
			return fmt.Errorf("%w: stored file %q content digest mismatch", ErrReportingAssetIntegrity, f.Path)
		}
		byPath[f.Path] = f
	}
	for _, a := range m.Assets {
		f, ok := byPath[a.Path]
		if !ok {
			return fmt.Errorf("%w: stored file %q is missing", ErrReportingAssetIntegrity, a.Path)
		}
		if f.Digest != a.Digest || len(f.Content) != a.Size {
			return fmt.Errorf("%w: stored file %q disagrees with manifest", ErrReportingAssetIntegrity, a.Path)
		}
		delete(byPath, a.Path)
	}
	if len(byPath) != 0 {
		return fmt.Errorf("%w: store has files not listed in manifest", ErrReportingAssetIntegrity)
	}
	return nil
}

// SaveReportingAssetBundleTx writes one immutable bundle and its files inside
// the caller's transaction. The files must exactly match the canonical manifest.
func SaveReportingAssetBundleTx(ctx context.Context, tx *sql.Tx, m ReportingAssetManifest, files []ReportingAssetFile) (*ReportingAssetBundle, error) {
	if tx == nil {
		return nil, fmt.Errorf("%w: transaction required", ErrReportingAssetInvalid)
	}
	canonical, digest, err := CanonicalReportingAssetManifest(m)
	if err != nil {
		return nil, err
	}
	var parsed ReportingAssetManifest
	if err := json.Unmarshal(canonical, &parsed); err != nil {
		return nil, fmt.Errorf("%w: decode canonical manifest: %v", ErrReportingAssetInvalid, err)
	}
	if err := verifyReportingAssetFiles(parsed, files); err != nil {
		return nil, err
	}
	// Normalize stored files to sorted order and ensure every content digest is
	// computed by this store, never trusted from a caller.
	sorted := append([]ReportingAssetFile(nil), files...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })
	for i := range sorted {
		sorted[i].Digest = sha256HexReporting(sorted[i].Content)
	}
	if err := verifyReportingAssetFiles(parsed, sorted); err != nil {
		return nil, err
	}
	var proposalArg any
	if parsed.ProposalID > 0 {
		proposalArg = parsed.ProposalID
	}
	var parentArg any
	if parsed.ParentBundleID > 0 {
		parentArg = parsed.ParentBundleID
	}
	var id int64
	var createdAt time.Time
	err = tx.QueryRowContext(ctx, `INSERT INTO reporting_asset_bundles
		(company_id, kind, proposal_id, parent_bundle_id, manifest_digest, manifest_text, created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7)
		RETURNING id, created_at`,
		parsed.CompanyID, parsed.Kind, proposalArg, parentArg, digest, string(canonical), parsed.CreatedBy).Scan(&id, &createdAt)
	if err != nil {
		return nil, fmt.Errorf("reporting asset bundle: insert: %w", err)
	}
	for _, f := range sorted {
		if _, err := tx.ExecContext(ctx, `INSERT INTO reporting_asset_files (bundle_id, path, digest, content)
			VALUES ($1,$2,$3,$4)`, id, f.Path, f.Digest, f.Content); err != nil {
			return nil, fmt.Errorf("reporting asset bundle: insert file %q: %w", f.Path, err)
		}
	}
	b := &ReportingAssetBundle{
		ID: id, CompanyID: parsed.CompanyID, Kind: parsed.Kind,
		ManifestDigest: digest, ManifestJSON: canonical, Manifest: parsed,
		Files: sorted, CreatedBy: parsed.CreatedBy, CreatedAt: createdAt,
	}
	if parsed.ProposalID > 0 {
		pid := parsed.ProposalID
		b.ProposalID = &pid
	}
	if parsed.ParentBundleID > 0 {
		pbid := parsed.ParentBundleID
		b.ParentBundleID = &pbid
	}
	return b, nil
}

type reportingAssetQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func loadReportingAssetBundleRow(ctx context.Context, q reportingAssetQuerier, companyID, id int64) (*ReportingAssetBundle, error) {
	if q == nil || companyID <= 0 || id <= 0 {
		return nil, nil
	}
	var b ReportingAssetBundle
	var proposalID, parentID sql.NullInt64
	var manifestText string
	err := q.QueryRowContext(ctx, `SELECT id, company_id, kind, proposal_id, parent_bundle_id,
		manifest_digest, manifest_text, created_by, created_at
		FROM reporting_asset_bundles WHERE id=$1 AND company_id=$2`, id, companyID).Scan(
		&b.ID, &b.CompanyID, &b.Kind, &proposalID, &parentID, &b.ManifestDigest, &manifestText, &b.CreatedBy, &b.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reporting asset bundle: load %d: %w", id, err)
	}
	b.ManifestJSON = []byte(manifestText)
	if sha256HexReporting(b.ManifestJSON) != b.ManifestDigest {
		return nil, fmt.Errorf("%w: bundle %d manifest digest mismatch", ErrReportingAssetIntegrity, b.ID)
	}
	m, err := decodeReportingAssetManifest(b.ManifestJSON)
	if err != nil {
		return nil, err
	}
	if m.CompanyID != b.CompanyID || m.Kind != b.Kind || m.CreatedBy != b.CreatedBy {
		return nil, fmt.Errorf("%w: bundle %d manifest metadata disagrees with row", ErrReportingAssetIntegrity, b.ID)
	}
	if proposalID.Valid {
		v := proposalID.Int64
		b.ProposalID = &v
		if m.ProposalID != v {
			return nil, fmt.Errorf("%w: bundle %d proposal id disagrees", ErrReportingAssetIntegrity, b.ID)
		}
	} else if m.ProposalID != 0 {
		return nil, fmt.Errorf("%w: bundle %d manifest names a proposal", ErrReportingAssetIntegrity, b.ID)
	}
	if parentID.Valid {
		v := parentID.Int64
		b.ParentBundleID = &v
		if m.ParentBundleID != v {
			return nil, fmt.Errorf("%w: bundle %d parent id disagrees", ErrReportingAssetIntegrity, b.ID)
		}
	} else if m.ParentBundleID != 0 {
		return nil, fmt.Errorf("%w: bundle %d manifest names a parent", ErrReportingAssetIntegrity, b.ID)
	}
	b.Manifest = m
	rows, err := q.QueryContext(ctx, `SELECT path, digest, content FROM reporting_asset_files
		WHERE bundle_id=$1 ORDER BY path`, b.ID)
	if err != nil {
		return nil, fmt.Errorf("reporting asset bundle: load files %d: %w", b.ID, err)
	}
	defer rows.Close()
	for rows.Next() {
		var f ReportingAssetFile
		if err := rows.Scan(&f.Path, &f.Digest, &f.Content); err != nil {
			return nil, fmt.Errorf("reporting asset bundle: scan file %d: %w", b.ID, err)
		}
		b.Files = append(b.Files, f)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := verifyReportingAssetFiles(m, b.Files); err != nil {
		return nil, err
	}
	return &b, nil
}

// GetReportingAssetBundle loads and integrity-checks one bundle by id, scoped
// to companyID. Missing or cross-company returns nil, nil.
func (d *DB) GetReportingAssetBundle(ctx context.Context, companyID, id int64) (*ReportingAssetBundle, error) {
	return loadReportingAssetBundleRow(ctx, d, companyID, id)
}

// GetReportingBaselineBundle loads the company's retained initial baseline
// bundle, or nil when none has been captured yet.
func (d *DB) GetReportingBaselineBundle(ctx context.Context, companyID int64) (*ReportingAssetBundle, error) {
	if d == nil || companyID <= 0 {
		return nil, nil
	}
	var id int64
	err := d.QueryRowContext(ctx, `SELECT id FROM reporting_asset_bundles
		WHERE company_id=$1 AND kind='baseline'`, companyID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reporting asset bundle: baseline lookup: %w", err)
	}
	return loadReportingAssetBundleRow(ctx, d, companyID, id)
}

// GetReportingProposalBundle loads the bundle linked to proposalID in companyID.
func (d *DB) GetReportingProposalBundle(ctx context.Context, companyID, proposalID int64) (*ReportingAssetBundle, error) {
	if d == nil || companyID <= 0 || proposalID <= 0 {
		return nil, nil
	}
	var id int64
	err := d.QueryRowContext(ctx, `SELECT pb.bundle_id FROM reporting_proposal_bundles pb
		JOIN reporting_asset_bundles b ON b.id=pb.bundle_id
		WHERE pb.proposal_id=$1 AND b.company_id=$2`, proposalID, companyID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reporting asset bundle: proposal lookup: %w", err)
	}
	return loadReportingAssetBundleRow(ctx, d, companyID, id)
}

// AttachReportingProposalBundleTx links one revision bundle to its proposal
// inside the approval transaction. The bundle must be a revision bundle for
// exactly this company and proposal, and the proposal must still be pending.
func AttachReportingProposalBundleTx(ctx context.Context, tx *sql.Tx, companyID, proposalID, bundleID int64) error {
	if tx == nil || companyID <= 0 || proposalID <= 0 || bundleID <= 0 {
		return fmt.Errorf("%w: company, proposal and bundle ids are required", ErrReportingAssetInvalid)
	}
	var status string
	var proposalCompany int64
	err := tx.QueryRowContext(ctx, `SELECT status, company_id FROM reporting_proposals WHERE id=$1`, proposalID).
		Scan(&status, &proposalCompany)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: proposal %d not found", ErrReportingAssetInvalid, proposalID)
	}
	if err != nil {
		return err
	}
	if proposalCompany != companyID {
		return fmt.Errorf("%w: proposal %d belongs to another company", ErrReportingAssetInvalid, proposalID)
	}
	if status != ReportingProposalStatusPending {
		return fmt.Errorf("%w: proposal %d is %s, not pending", ErrReportingAssetConflict, proposalID, status)
	}
	var kind string
	var bundleCompany int64
	var bundleProposal sql.NullInt64
	err = tx.QueryRowContext(ctx, `SELECT kind, company_id, proposal_id FROM reporting_asset_bundles WHERE id=$1`, bundleID).
		Scan(&kind, &bundleCompany, &bundleProposal)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: bundle %d not found", ErrReportingAssetInvalid, bundleID)
	}
	if err != nil {
		return err
	}
	if bundleCompany != companyID || kind != ReportingAssetKindRevision || !bundleProposal.Valid || bundleProposal.Int64 != proposalID {
		return fmt.Errorf("%w: bundle %d is not this proposal's revision bundle", ErrReportingAssetInvalid, bundleID)
	}
	var existing int64
	err = tx.QueryRowContext(ctx, `SELECT bundle_id FROM reporting_proposal_bundles WHERE proposal_id=$1`, proposalID).Scan(&existing)
	if err == nil {
		if existing == bundleID {
			return nil
		}
		return fmt.Errorf("%w: proposal %d already has bundle %d", ErrReportingAssetConflict, proposalID, existing)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO reporting_proposal_bundles (proposal_id, bundle_id) VALUES ($1,$2)`, proposalID, bundleID); err != nil {
		return fmt.Errorf("reporting asset bundle: attach proposal %d: %w", proposalID, err)
	}
	return nil
}

// ReportingRestoreState is the company's explicit rollback restore target.
type ReportingRestoreState struct {
	CompanyID        int64
	BundleID         int64
	TargetProposalID int64
	UpdatedBy        string
	UpdatedAt        time.Time
}

// GetReportingRestoreState returns the explicit restore state, or nil.
func (d *DB) GetReportingRestoreState(ctx context.Context, companyID int64) (*ReportingRestoreState, error) {
	if d == nil || companyID <= 0 {
		return nil, nil
	}
	var s ReportingRestoreState
	err := d.QueryRowContext(ctx, `SELECT company_id, bundle_id, target_proposal_id, updated_by, updated_at
		FROM reporting_restore_state WHERE company_id=$1`, companyID).
		Scan(&s.CompanyID, &s.BundleID, &s.TargetProposalID, &s.UpdatedBy, &s.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reporting restore state: load: %w", err)
	}
	return &s, nil
}

// SetReportingRestoreStateTx writes the explicit restore target inside the
// rollback decision transaction. The bundle must belong to the company and
// match the target kind/proposal.
func SetReportingRestoreStateTx(ctx context.Context, tx *sql.Tx, companyID, bundleID, targetProposalID int64, actor string) error {
	if tx == nil || companyID <= 0 || bundleID <= 0 || targetProposalID < 0 || strings.TrimSpace(actor) == "" {
		return fmt.Errorf("%w: invalid restore state", ErrReportingAssetInvalid)
	}
	var kind string
	var bundleCompany int64
	var proposalID sql.NullInt64
	err := tx.QueryRowContext(ctx, `SELECT kind, company_id, proposal_id FROM reporting_asset_bundles WHERE id=$1`, bundleID).
		Scan(&kind, &bundleCompany, &proposalID)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: bundle %d not found", ErrReportingAssetInvalid, bundleID)
	}
	if err != nil {
		return err
	}
	if bundleCompany != companyID {
		return fmt.Errorf("%w: bundle %d belongs to another company", ErrReportingAssetInvalid, bundleID)
	}
	if targetProposalID == 0 {
		if kind != ReportingAssetKindBaseline {
			return fmt.Errorf("%w: baseline restore target requires a baseline bundle", ErrReportingAssetInvalid)
		}
	} else {
		if kind != ReportingAssetKindRevision || !proposalID.Valid || proposalID.Int64 != targetProposalID {
			return fmt.Errorf("%w: revision restore target does not match bundle", ErrReportingAssetInvalid)
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO reporting_restore_state
		(company_id, bundle_id, target_proposal_id, updated_by, updated_at)
		VALUES ($1,$2,$3,$4,now())
		ON CONFLICT (company_id) DO UPDATE SET
			bundle_id=EXCLUDED.bundle_id, target_proposal_id=EXCLUDED.target_proposal_id,
			updated_by=EXCLUDED.updated_by, updated_at=now()`,
		companyID, bundleID, targetProposalID, actor)
	if err != nil {
		return fmt.Errorf("reporting restore state: set: %w", err)
	}
	return nil
}

// ClearReportingRestoreStateTx removes an explicit restore override (called
// when a new revision is approved).
func ClearReportingRestoreStateTx(ctx context.Context, tx *sql.Tx, companyID int64) error {
	if tx == nil || companyID <= 0 {
		return nil
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM reporting_restore_state WHERE company_id=$1`, companyID)
	if err != nil {
		return fmt.Errorf("reporting restore state: clear: %w", err)
	}
	return nil
}

type reportingAssetExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// RecordReportingIntegrityEvent appends one integrity event (best effort at
// call sites, but this method returns errors so tests can assert failures).
func RecordReportingIntegrityEvent(ctx context.Context, q reportingAssetExecer, companyID int64, bundleID, proposalID int64, reasonCode, detail, actor string) error {
	if q == nil || companyID <= 0 {
		return fmt.Errorf("%w: company is required", ErrReportingAssetInvalid)
	}
	reasonCode = strings.TrimSpace(reasonCode)
	if reasonCode == "" || len(reasonCode) > 64 {
		return fmt.Errorf("%w: reason code is invalid", ErrReportingAssetInvalid)
	}
	detail = strings.TrimSpace(detail)
	if len(detail) > 4000 {
		detail = detail[:4000]
	}
	_, err := q.ExecContext(ctx, `INSERT INTO reporting_integrity_events
		(company_id, bundle_id, proposal_id, reason_code, detail, created_by)
		VALUES ($1,$2,$3,$4,$5,$6)`,
		companyID, maxInt64(bundleID, 0), maxInt64(proposalID, 0), reasonCode, detail, strings.TrimSpace(actor))
	if err != nil {
		return fmt.Errorf("reporting integrity event: %w", err)
	}
	return nil
}

func maxInt64(v, min int64) int64 {
	if v < min {
		return min
	}
	return v
}

// ListReportingIntegrityEvents returns a company's integrity history newest first.
func (d *DB) ListReportingIntegrityEvents(ctx context.Context, companyID int64, limit int) ([]ReportingIntegrityEvent, error) {
	if d == nil || companyID <= 0 {
		return []ReportingIntegrityEvent{}, nil
	}
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	rows, err := d.QueryContext(ctx, `SELECT id, company_id, bundle_id, proposal_id, reason_code, detail, created_by, created_at
		FROM reporting_integrity_events WHERE company_id=$1 ORDER BY id DESC LIMIT $2`, companyID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ReportingIntegrityEvent{}
	for rows.Next() {
		var e ReportingIntegrityEvent
		if err := rows.Scan(&e.ID, &e.CompanyID, &e.BundleID, &e.ProposalID, &e.ReasonCode, &e.Detail, &e.CreatedBy, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// DeleteUnreferencedReportingAssetBundles is the retention-cleanup primitive.
// It deletes only bundles older than cutoff that are referenced by no proposal
// link, no restore state, and no child bundle as parent. Referenced retained
// artifacts are never removed.
func (d *DB) DeleteUnreferencedReportingAssetBundles(ctx context.Context, companyID int64, olderThan time.Time) (int64, error) {
	if d == nil || companyID <= 0 {
		return 0, fmt.Errorf("%w: company is required", ErrReportingAssetInvalid)
	}
	res, err := d.ExecContext(ctx, `DELETE FROM reporting_asset_bundles b
		WHERE b.company_id=$1 AND b.created_at < $2
		  AND NOT EXISTS (SELECT 1 FROM reporting_proposal_bundles pb WHERE pb.bundle_id=b.id)
		  AND NOT EXISTS (SELECT 1 FROM reporting_restore_state rs WHERE rs.bundle_id=b.id)
		  AND NOT EXISTS (SELECT 1 FROM reporting_asset_bundles child WHERE child.parent_bundle_id=b.id)`,
		companyID, olderThan)
	if err != nil {
		return 0, fmt.Errorf("reporting asset bundle: prune: %w", err)
	}
	return res.RowsAffected()
}

// ReportingAssetQuerier is the query surface shared by *DB and *sql.Tx so
// approval/rollback callbacks can verify retained bundles inside the decision
// transaction.
type ReportingAssetQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// LoadReportingAssetBundle is the transaction-aware form of
// GetReportingAssetBundle.
func LoadReportingAssetBundle(ctx context.Context, q ReportingAssetQuerier, companyID, id int64) (*ReportingAssetBundle, error) {
	return loadReportingAssetBundleRow(ctx, q, companyID, id)
}

// LoadReportingBaselineBundle is the transaction-aware baseline lookup.
func LoadReportingBaselineBundle(ctx context.Context, q ReportingAssetQuerier, companyID int64) (*ReportingAssetBundle, error) {
	if q == nil || companyID <= 0 {
		return nil, nil
	}
	var id int64
	err := q.QueryRowContext(ctx, `SELECT id FROM reporting_asset_bundles
		WHERE company_id=$1 AND kind='baseline'`, companyID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reporting asset bundle: baseline lookup: %w", err)
	}
	return loadReportingAssetBundleRow(ctx, q, companyID, id)
}

// LoadReportingProposalBundle is the transaction-aware proposal bundle lookup.
func LoadReportingProposalBundle(ctx context.Context, q ReportingAssetQuerier, companyID, proposalID int64) (*ReportingAssetBundle, error) {
	if q == nil || companyID <= 0 || proposalID <= 0 {
		return nil, nil
	}
	var id int64
	err := q.QueryRowContext(ctx, `SELECT pb.bundle_id FROM reporting_proposal_bundles pb
		JOIN reporting_asset_bundles b ON b.id=pb.bundle_id
		WHERE pb.proposal_id=$1 AND b.company_id=$2`, proposalID, companyID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reporting asset bundle: proposal lookup: %w", err)
	}
	return loadReportingAssetBundleRow(ctx, q, companyID, id)
}

// LoadReportingRestoreState is the transaction-aware restore-state lookup.
func LoadReportingRestoreState(ctx context.Context, q interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}, companyID int64) (*ReportingRestoreState, error) {
	if q == nil || companyID <= 0 {
		return nil, nil
	}
	var s ReportingRestoreState
	err := q.QueryRowContext(ctx, `SELECT company_id, bundle_id, target_proposal_id, updated_by, updated_at
		FROM reporting_restore_state WHERE company_id=$1`, companyID).
		Scan(&s.CompanyID, &s.BundleID, &s.TargetProposalID, &s.UpdatedBy, &s.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reporting restore state: load: %w", err)
	}
	return &s, nil
}
