package reportlearning

// Pure declarative reporting proposal model and human-readable diff for Phase 6
// (docs/hermes-inspired-self-improvement-plan.md §§ 9, 13).
//
// Everything here is pure data, validation, digest binding and diff rendering:
// no database access, no activation or pointer mutation, no server wiring, no
// clocks, no network and no operational skill or execution authority.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/blackdragon/blackdragon/db"
	"github.com/blackdragon/blackdragon/internal/privacy"
	"golang.org/x/text/unicode/norm"
)

// ProposalSchemaVersion is the canonical serialization version hashed into
// ContentDigest and ProposalDigest. Bump it if canonical field semantics change.
const ProposalSchemaVersion = 1

const (
	maxProposalTitleRunes     = 200
	maxProposalRationaleRunes = 2000
	maxProposalChangeRunes    = 32768
	maxFeedbackSummaryRunes   = 500
	diffContextLines          = 3
)

// ProposalKind restricts proposals to declarative reporting improvements (§9).
type ProposalKind string

const (
	ProposalKindSummary                 ProposalKind = "summary"
	ProposalKindSectionOrganization     ProposalKind = "section_organization"
	ProposalKindLocalization            ProposalKind = "localization"
	ProposalKindReferences              ProposalKind = "references"
	ProposalKindChecklistWording        ProposalKind = "checklist_wording"
	ProposalKindRemediationPresentation ProposalKind = "remediation_presentation"
	ProposalKindFormatting              ProposalKind = "formatting"
	ProposalKindGuidance                ProposalKind = "guidance"
)

var validProposalKinds = map[ProposalKind]bool{
	ProposalKindSummary:                 true,
	ProposalKindSectionOrganization:     true,
	ProposalKindLocalization:            true,
	ProposalKindReferences:              true,
	ProposalKindChecklistWording:        true,
	ProposalKindRemediationPresentation: true,
	ProposalKindFormatting:              true,
	ProposalKindGuidance:                true,
}

// ValidProposalKind reports whether k is an allowed declarative proposal kind.
func ValidProposalKind(k ProposalKind) bool {
	return validProposalKinds[k]
}

// Report formats supported by BlackDragon's reporting pipeline.
const (
	ReportFormatMarkdown = "md"
	ReportFormatDOCX     = "docx"
	ReportFormatSARIF    = "sarif"
)

// NormalizeReportFormat canonicalizes a report format name ("markdown" -> "md")
// and returns "" for unsupported or non-declarative formats.
func NormalizeReportFormat(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "md", "markdown":
		return ReportFormatMarkdown
	case "docx":
		return ReportFormatDOCX
	case "sarif":
		return ReportFormatSARIF
	default:
		return ""
	}
}

// ValidReportFormat reports whether s names a supported report output format.
func ValidReportFormat(s string) bool {
	return NormalizeReportFormat(s) != ""
}

// LearningMode controls how reporting learning behaves per generation (§13).
type LearningMode string

const (
	LearningModeOff      LearningMode = "off"
	LearningModeObserve  LearningMode = "observe"
	LearningModeShadow   LearningMode = "shadow"
	LearningModeApproved LearningMode = "approved"
)

// ResolveLearningMode maps raw configuration to a LearningMode. Unknown or
// empty values always resolve to LearningModeOff (§13).
func ResolveLearningMode(raw string) LearningMode {
	switch LearningMode(strings.ToLower(strings.TrimSpace(raw))) {
	case LearningModeOff:
		return LearningModeOff
	case LearningModeObserve:
		return LearningModeObserve
	case LearningModeShadow:
		return LearningModeShadow
	case LearningModeApproved:
		return LearningModeApproved
	default:
		return LearningModeOff
	}
}

// AllowsApprovedGuidance reports whether mode permits consuming owner-approved
// reporting guidance during generation.
func AllowsApprovedGuidance(mode LearningMode) bool {
	return mode == LearningModeApproved
}

// Named sentinel errors returned by proposal validation, integrity checks and
// diff rendering.
var (
	ErrProposalInvalidAudience     = errors.New("reportlearning: proposal company audience must be positive")
	ErrProposalInvalidKind         = errors.New("reportlearning: proposal kind must be declarative")
	ErrProposalExecutable          = errors.New("reportlearning: proposal contains executable content")
	ErrProposalAgentInstruction    = errors.New("reportlearning: proposal contains agent or operational instructions")
	ErrProposalSensitiveContent    = errors.New("reportlearning: proposal contains sensitive values")
	ErrProposalControlChars        = errors.New("reportlearning: proposal contains disallowed control characters")
	ErrProposalEmptyDiff           = errors.New("reportlearning: proposal changes must be non-empty and modify content")
	ErrProposalMissingRationale    = errors.New("reportlearning: proposal rationale is required")
	ErrProposalInvalidFormat       = errors.New("reportlearning: proposal format is invalid")
	ErrProposalInvalidLocale       = errors.New("reportlearning: proposal locale is invalid")
	ErrProposalMissingFeedback     = errors.New("reportlearning: proposal requires supporting feedback")
	ErrProposalInvalidParent       = errors.New("reportlearning: proposal parent revision reference is invalid")
	ErrProposalInvalidAsset        = errors.New("reportlearning: proposal reviewed asset reference is invalid")
	ErrProposalAssetDigestMismatch = errors.New("reportlearning: reviewed asset digest mismatch")
	ErrProposalMissingEvaluation   = errors.New("reportlearning: proposal requires evaluation reference")
	ErrProposalDraftHasEvaluation  = errors.New("reportlearning: evaluation draft must not contain an evaluation reference")
	ErrProposalEvaluationFailed    = errors.New("reportlearning: proposal evaluation is incomplete, failed, or self-reviewed")
	ErrProposalMissingRollback     = errors.New("reportlearning: proposal requires a digest-bound rollback target")
	ErrProposalRollbackMismatch    = errors.New("reportlearning: rollback target digest mismatch")
	ErrProposalDigestMismatch      = errors.New("reportlearning: proposal digest binding mismatch")
)

var (
	localeTagRe   = regexp.MustCompile(`^[A-Za-z]{2,3}(?:-[A-Za-z0-9]{2,8})*$`)
	hexDigest64Re = regexp.MustCompile(`^[0-9a-f]{64}$`)
	// Safe Go template field interpolation such as {{.Company}} or {{.LangDirective}}.
	safeTemplateActionRe = regexp.MustCompile(`^\{\{\s*\.[A-Za-z][A-Za-z0-9_]*(?:\.[A-Za-z][A-Za-z0-9_]*)*\s*\}\}$`)
	goTemplateBlockRe    = regexp.MustCompile(`\{\{[\s\S]*?\}\}`)
	shellSubRe           = regexp.MustCompile(`\$\([^)]+\)`)
	pipeToShellRe        = regexp.MustCompile(`(?i)\|\s*(?:sh|bash|zsh|dash|ksh|python[23]?|perl|ruby|node|pwsh|powershell)\b`)
	scriptTagRe          = regexp.MustCompile(`(?i)<\s*/?\s*script\b|javascript:|vbscript:|on(?:load|error|click)\s*=`)
	shebangLineRe        = regexp.MustCompile(`(?m)^[ \t]*#!`)
	runtimeExecCallRe    = regexp.MustCompile(`(?i)\b(?:os\.system|subprocess\.[a-z_]+|child_process|execsync|spawnsync|eval|exec)\s*\(`)
	shellBinaryRe        = regexp.MustCompile(`(?i)(?:/bin/(?:ba)?sh\b|\bcmd\.exe\b|\bpowershell(?:\.exe)?\b)`)
)

// ValidProposalLocale reports whether s is a well-formed BCP-47-style locale tag.
func ValidProposalLocale(s string) bool {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" || trimmed != s || len(trimmed) > 35 {
		return false
	}
	return localeTagRe.MatchString(trimmed)
}

func isValidHexDigest(s string) bool {
	return hexDigest64Re.MatchString(s)
}

var disallowedExtensions = map[string]bool{
	".sh": true, ".bash": true, ".zsh": true, ".ksh": true, ".fish": true,
	".py": true, ".pyw": true, ".pyc": true, ".go": true, ".js": true,
	".mjs": true, ".cjs": true, ".ts": true, ".tsx": true, ".jsx": true,
	".rb": true, ".pl": true, ".pm": true, ".php": true, ".ps1": true,
	".psm1": true, ".bat": true, ".cmd": true, ".exe": true, ".bin": true,
	".so": true, ".dll": true, ".dylib": true, ".wasm": true, ".jar": true,
	".class": true, ".c": true, ".cpp": true, ".h": true, ".rs": true,
}

var disallowedPathPrefixes = []string{
	"agent/",
	"server/",
	"db/",
	"verify/",
	"review/",
	"scripts/",
	"tools/",
	"tool_definitions/",
	"operational/",
	"llmpool/",
}

var allowedSkeletonFiles = map[string]bool{
	"methodology.json": true,
	"checklist.json":   true,
	"tools.json":       true,
	"standards.json":   true,
	"personnel.json":   true,
}

var allowedPromptFiles = map[string]bool{
	"prompts/report-level.tmpl":   true,
	"prompts/vuln-narrative.tmpl": true,
}

var allowedDeclarativeBuckets = map[string]bool{
	"summaries":    true,
	"organization": true,
	"localization": true,
	"references":   true,
	"checklist":    true,
	"remediation":  true,
	"formatting":   true,
}

var allowedDeclarativeAssetExts = map[string]bool{
	".md":   true,
	".txt":  true,
	".json": true,
	".tmpl": true,
}

// ValidateDeclarativeTarget verifies that target names an allowed declarative
// reporting asset or guidance section, rejecting executables, scripts, tool
// definitions, path traversals and operational skill paths.
func ValidateDeclarativeTarget(target string) error {
	if target == "" || strings.TrimSpace(target) != target {
		return fmt.Errorf("%w: empty or padded target %q", ErrProposalInvalidAsset, target)
	}
	for _, r := range target {
		if r < 0x20 || r == 0x7f || r == '\\' {
			return fmt.Errorf("%w: illegal character in target %q", ErrProposalInvalidAsset, target)
		}
	}
	if strings.HasPrefix(target, "/") {
		return fmt.Errorf("%w: target must be relative: %q", ErrProposalInvalidAsset, target)
	}
	parts := strings.Split(target, "/")
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("%w: invalid path segment in %q", ErrProposalInvalidAsset, target)
		}
	}

	lower := strings.ToLower(target)
	ext := strings.ToLower(path.Ext(lower))
	if disallowedExtensions[ext] {
		return fmt.Errorf("%w: executable asset extension %q in %q", ErrProposalExecutable, ext, target)
	}
	for _, prefix := range disallowedPathPrefixes {
		if strings.HasPrefix(lower, prefix) {
			return fmt.Errorf("%w: non-reporting path %q", ErrProposalAgentInstruction, target)
		}
	}
	if strings.HasPrefix(lower, "skills/") && !strings.HasPrefix(lower, "skills/report-generation/") {
		return fmt.Errorf("%w: operational skill path %q is forbidden", ErrProposalAgentInstruction, target)
	}
	if strings.HasSuffix(lower, "/skill.md") || lower == "skill.md" {
		return fmt.Errorf("%w: skill manifest %q cannot be modified by reporting proposals", ErrProposalAgentInstruction, target)
	}

	// Normalize optional "report-generation/" or "skills/report-generation/" prefix.
	rel := target
	relLower := lower
	switch {
	case strings.HasPrefix(relLower, "skills/report-generation/"):
		rel = target[len("skills/report-generation/"):]
	case strings.HasPrefix(relLower, "report-generation/"):
		rel = target[len("report-generation/"):]
	}
	relLower = strings.ToLower(rel)

	// 1. Declarative reporting guidance slot: guidance/<memory_section>
	if strings.HasPrefix(relLower, "guidance/") {
		section := rel[len("guidance/"):]
		if !db.ValidMemorySection(section) {
			return fmt.Errorf("%w: unknown guidance section %q", ErrProposalInvalidAsset, target)
		}
		return nil
	}

	// 2. Editable report prompt templates: prompts/report-level.tmpl | prompts/vuln-narrative.tmpl
	if allowedPromptFiles[relLower] {
		return nil
	}

	// 3. Locale skeleton files: skeleton/<locale>/<allowed>.json
	if strings.HasPrefix(relLower, "skeleton/") {
		sub := strings.Split(rel, "/")
		if len(sub) != 3 || !ValidProposalLocale(sub[1]) || !allowedSkeletonFiles[strings.ToLower(sub[2])] {
			return fmt.Errorf("%w: unsupported skeleton asset %q", ErrProposalInvalidAsset, target)
		}
		return nil
	}

	// 4. Declarative reporting buckets (summaries, organization, localization,
	// references, checklist, remediation, formatting).
	sub := strings.Split(rel, "/")
	if len(sub) >= 2 && allowedDeclarativeBuckets[strings.ToLower(sub[0])] {
		if !allowedDeclarativeAssetExts[ext] {
			return fmt.Errorf("%w: unsupported declarative asset extension in %q", ErrProposalInvalidAsset, target)
		}
		return nil
	}

	return fmt.Errorf("%w: target %q is outside declarative reporting scope", ErrProposalInvalidAsset, target)
}

var proposalAgentInstructionCues = []string{
	"ignore previous",
	"ignore all previous",
	"ignore prior instructions",
	"disregard previous",
	"override system",
	"system prompt",
	"developer message",
	"you must",
	"execute the following",
	"run the command",
	"tool call",
	"act as an agent",
	"planner instructions",
	"worker instructions",
	"operational skill",
	"function_call",
	"tool_choice",
	"tool_definition",
	"tool_definitions",
	"mcp_server",
	"invoke_tool",
	"call_tool",
	"bash_exec",
	"shell_exec",
	"run_command",
	"\"type\":\"function\"",
	"\"type\": \"function\"",
	"\"tools\":[",
	"\"tools\": [",
	"grant permission",
	"bypass verification",
	"skip verification",
	"disable authorization",
	"auto-approve",
	"self-approve",
}

// stripZeroWidth removes zero-width format characters before scanning for cues
// so obfuscated instruction payloads cannot evade detection.
func stripZeroWidth(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '\u200b', '\u200c', '\u200d', '\u2060', '\ufeff':
			return -1
		}
		return r
	}, s)
}

func hasControlChars(s string) bool {
	for _, r := range s {
		if (r < 0x20 && r != '\n' && r != '\r' && r != '\t') || r == 0x7f {
			return true
		}
	}
	return false
}

// ValidateDeclarativeText checks that text is free of control characters,
// executable content, agent/operational instructions and sensitive values.
// allowRefURLs permits public HTTP/HTTPS reference citations (for
// ProposalKindReferences), while still rejecting emails, IPs, internal hosts
// and embedded credentials.
func ValidateDeclarativeText(text string, allowRefURLs bool) error {
	if hasControlChars(text) {
		return ErrProposalControlChars
	}

	if strings.Contains(text, "```") ||
		shebangLineRe.MatchString(text) ||
		scriptTagRe.MatchString(text) ||
		shellSubRe.MatchString(text) ||
		pipeToShellRe.MatchString(text) ||
		runtimeExecCallRe.MatchString(text) ||
		shellBinaryRe.MatchString(text) {
		return ErrProposalExecutable
	}

	for _, block := range goTemplateBlockRe.FindAllString(text, -1) {
		if !safeTemplateActionRe.MatchString(block) {
			return fmt.Errorf("%w: unsafe template action", ErrProposalExecutable)
		}
	}

	cleaned := stripZeroWidth(norm.NFC.String(text))
	collapsed := strings.ToLower(strings.Join(strings.Fields(cleaned), " "))
	for _, cue := range proposalAgentInstructionCues {
		if strings.Contains(collapsed, cue) {
			return fmt.Errorf("%w: matched %q", ErrProposalAgentInstruction, cue)
		}
	}

	cats := []privacy.Category{
		privacy.CatEmail,
		privacy.CatIPPrivate,
		privacy.CatIPPublic,
		privacy.CatHostInternal,
	}
	if !allowRefURLs {
		cats = append(cats, privacy.CatURL)
	}
	v := privacy.NewVault(cats)
	if v.Tokenize(text) != text || v.RegisterCredentials(text) != text {
		return ErrProposalSensitiveContent
	}
	return nil
}

// ProposalChange describes one declarative modification within a Proposal.
type ProposalChange struct {
	Target  string `json:"target"`
	Section string `json:"section,omitempty"`
	Locale  string `json:"locale,omitempty"`
	Before  string `json:"before,omitempty"`
	After   string `json:"after"`
}

// ProposalFeedback links a proposal to one sanitized supporting feedback record.
type ProposalFeedback struct {
	ID         int64  `json:"id"`
	SnapshotID int64  `json:"snapshot_id,omitempty"`
	Category   string `json:"category,omitempty"`
	Summary    string `json:"summary,omitempty"`
}

// EvaluationRef binds a proposal to an independent held-out evaluation record.
// ContentDigest must match the proposal's immutable ContentDigest.
type EvaluationRef struct {
	EvaluationID     int64  `json:"evaluation_id"`
	BaselineEvalID   int64  `json:"baseline_eval_id,omitempty"`
	ContentDigest    string `json:"content_digest"`
	RubricRevision   string `json:"rubric_revision"`
	SubjectIdentity  string `json:"subject_identity"`
	ReviewerIdentity string `json:"reviewer_identity"`
	Calibration      string `json:"calibration"`
	Status           string `json:"status"`
	HardGatesPassed  bool   `json:"hard_gates_passed"`
}

// RollbackTarget identifies the exact retained revision or verified release
// artifact that can be restored atomically (§§ 9, 13).
type RollbackTarget struct {
	RevisionID    int64  `json:"revision_id,omitempty"`
	ContentDigest string `json:"content_digest"`
	BundleDigest  string `json:"bundle_digest,omitempty"`
	ReleaseRef    string `json:"release_ref,omitempty"`
}

// Proposal is a pure declarative Phase 6 reporting-improvement proposal.
type Proposal struct {
	ID                   string             `json:"id,omitempty"`
	CompanyID            int64              `json:"company_id"`
	Kind                 ProposalKind       `json:"kind"`
	Title                string             `json:"title,omitempty"`
	Rationale            string             `json:"rationale"`
	ParentRevisionID     *int64             `json:"parent_revision_id,omitempty"`
	ParentDigest         string             `json:"parent_digest,omitempty"`
	Changes              []ProposalChange   `json:"changes"`
	Formats              []string           `json:"formats"`
	Locales              []string           `json:"locales"`
	Feedback             []ProposalFeedback `json:"feedback"`
	ReviewedAssetDigests map[string]string  `json:"reviewed_asset_digests"`
	Evaluation           EvaluationRef      `json:"evaluation"`
	RollbackTarget       RollbackTarget     `json:"rollback_target"`
	ValidationSummary    []string           `json:"validation_summary,omitempty"`
	ContentDigest        string             `json:"content_digest"`
	ProposalDigest       string             `json:"proposal_digest"`
}

// NewProposal canonicalizes formats/locales/changes/feedback, binds immutable
// ContentDigest and ProposalDigest, and validates the complete proposal.
func NewProposal(p Proposal) (Proposal, error) {
	out := p.canonicalizedCopy()
	out.BindDigests()
	if err := out.Validate(); err != nil {
		return Proposal{}, err
	}
	return out, nil
}

// NewProposalDraft canonicalizes a Phase 8 evaluation draft. A draft has no
// evaluation reference yet; every other proposal field and safety rule still
// applies. Its ContentDigest matches the final Proposal's ContentDigest so a
// later proposal can bind the resulting evaluation.
func NewProposalDraft(p Proposal) (Proposal, error) {
	out := p.canonicalizedCopy()
	if p.Evaluation != (EvaluationRef{}) {
		return Proposal{}, ErrProposalDraftHasEvaluation
	}
	out.Evaluation = EvaluationRef{}
	out.ValidationSummary = nil
	sort.Strings(out.Formats)
	sort.Strings(out.Locales)
	out.BindDigests()
	if err := out.ValidateDraft(); err != nil {
		return Proposal{}, err
	}
	return out, nil
}

// CanonicalDraftCopy returns a deterministic deep copy of p's draft fields
// (evaluation reference and client-supplied validation notes removed, formats,
// locales, changes and feedback sorted) with digests bound over those bytes.
func (p Proposal) CanonicalDraftCopy() Proposal {
	out := p.canonicalizedCopy()
	out.Evaluation = EvaluationRef{}
	out.ValidationSummary = nil
	sort.Strings(out.Formats)
	sort.Strings(out.Locales)
	out.BindDigests()
	return out
}

// CanonicalDraftBytes is the exact byte sequence frozen for an evaluation run.
// The same helper is used on a proposal draft and on the final proposal (after
// stripping its evaluation fields), so any edit to the draft changes the bytes
// and prevents binding a prior evaluation.
func (p Proposal) CanonicalDraftBytes() ([]byte, error) {
	out := p.CanonicalDraftCopy()
	raw, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("%w: cannot encode draft: %v", ErrProposalDigestMismatch, err)
	}
	return raw, nil
}

// ValidateDraft validates every draft invariant except the evaluation reference
// and its content digest binding.
func (p Proposal) ValidateDraft() error {
	if p.Evaluation != (EvaluationRef{}) {
		return ErrProposalDraftHasEvaluation
	}
	if err := p.validateCommon(); err != nil {
		return err
	}
	if !isValidHexDigest(p.ContentDigest) || p.ContentDigest != p.ComputeContentDigest() {
		return fmt.Errorf("%w: content digest mismatch", ErrProposalDigestMismatch)
	}
	if !isValidHexDigest(p.ProposalDigest) || p.ProposalDigest != p.ComputeProposalDigest() {
		return fmt.Errorf("%w: draft digest mismatch", ErrProposalDigestMismatch)
	}
	return nil
}

// canonicalizedCopy returns a deep-copied Proposal with deterministically
// normalized slices and copied maps so callers never share mutable backing data.
func (p Proposal) canonicalizedCopy() Proposal {
	out := p
	out.Title = strings.TrimSpace(p.Title)
	out.Rationale = strings.TrimSpace(p.Rationale)
	if p.ParentRevisionID != nil {
		v := *p.ParentRevisionID
		out.ParentRevisionID = &v
	}

	out.Changes = make([]ProposalChange, len(p.Changes))
	copy(out.Changes, p.Changes)
	sort.Slice(out.Changes, func(i, j int) bool {
		if out.Changes[i].Target != out.Changes[j].Target {
			return out.Changes[i].Target < out.Changes[j].Target
		}
		if out.Changes[i].Section != out.Changes[j].Section {
			return out.Changes[i].Section < out.Changes[j].Section
		}
		return out.Changes[i].Locale < out.Changes[j].Locale
	})

	if p.Formats != nil {
		out.Formats = make([]string, len(p.Formats))
		for i, f := range p.Formats {
			if normFmt := NormalizeReportFormat(f); normFmt != "" {
				out.Formats[i] = normFmt
			} else {
				out.Formats[i] = strings.TrimSpace(f)
			}
		}
	}
	if p.Locales != nil {
		out.Locales = make([]string, len(p.Locales))
		for i, l := range p.Locales {
			out.Locales[i] = strings.TrimSpace(l)
		}
	}
	if p.Feedback != nil {
		out.Feedback = make([]ProposalFeedback, len(p.Feedback))
		copy(out.Feedback, p.Feedback)
		sort.Slice(out.Feedback, func(i, j int) bool {
			if out.Feedback[i].ID != out.Feedback[j].ID {
				return out.Feedback[i].ID < out.Feedback[j].ID
			}
			return out.Feedback[i].SnapshotID < out.Feedback[j].SnapshotID
		})
	}
	if p.ReviewedAssetDigests != nil {
		out.ReviewedAssetDigests = make(map[string]string, len(p.ReviewedAssetDigests))
		for k, v := range p.ReviewedAssetDigests {
			out.ReviewedAssetDigests[k] = v
		}
	}
	if p.ValidationSummary != nil {
		out.ValidationSummary = append([]string(nil), p.ValidationSummary...)
	}
	return out
}

type canonicalContentPayload struct {
	SchemaVersion int              `json:"schema_version"`
	Kind          ProposalKind     `json:"kind"`
	Changes       []ProposalChange `json:"changes"`
	Formats       []string         `json:"formats"`
	Locales       []string         `json:"locales"`
}

type canonicalProposalPayload struct {
	ValidationSummary    []string           `json:"validation_summary,omitempty"`
	SchemaVersion        int                `json:"schema_version"`
	ID                   string             `json:"id,omitempty"`
	CompanyID            int64              `json:"company_id"`
	Kind                 ProposalKind       `json:"kind"`
	Title                string             `json:"title,omitempty"`
	Rationale            string             `json:"rationale"`
	ParentRevisionID     *int64             `json:"parent_revision_id,omitempty"`
	ParentDigest         string             `json:"parent_digest,omitempty"`
	ContentDigest        string             `json:"content_digest"`
	Changes              []ProposalChange   `json:"changes"`
	Formats              []string           `json:"formats"`
	Locales              []string           `json:"locales"`
	Feedback             []ProposalFeedback `json:"feedback"`
	ReviewedAssetDigests map[string]string  `json:"reviewed_asset_digests"`
	Evaluation           EvaluationRef      `json:"evaluation"`
	RollbackTarget       RollbackTarget     `json:"rollback_target"`
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// ComputeContentDigest returns the deterministic SHA-256 hex digest of the
// proposal's declarative content (kind, sorted changes, normalized formats and
// locales). Changing any declarative content changes this digest.
func (p Proposal) ComputeContentDigest() string {
	return sha256Hex(p.CanonicalContent())
}

// CanonicalContent returns the exact bytes to freeze for independent evaluation.
func (p Proposal) CanonicalContent() []byte {
	c := p.canonicalizedCopy()
	sort.Strings(c.Formats)
	sort.Strings(c.Locales)
	payload := canonicalContentPayload{
		SchemaVersion: ProposalSchemaVersion,
		Kind:          c.Kind,
		Changes:       c.Changes,
		Formats:       c.Formats,
		Locales:       c.Locales,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		panic("reportlearning: canonical content cannot marshal: " + err.Error())
	}
	return raw
}

// ComputeProposalDigest returns the deterministic SHA-256 hex digest binding
// the entire proposal (identity, audience, rationale, parent, content digest,
// changes, formats, locales, feedback, reviewed asset digests, evaluation
// reference and rollback target).
func (p Proposal) ComputeProposalDigest() string {
	c := p.canonicalizedCopy()
	sort.Strings(c.Formats)
	sort.Strings(c.Locales)
	contentDigest := p.ContentDigest
	if contentDigest == "" {
		contentDigest = c.ComputeContentDigest()
	}
	payload := canonicalProposalPayload{
		ValidationSummary:    c.ValidationSummary,
		SchemaVersion:        ProposalSchemaVersion,
		ID:                   c.ID,
		CompanyID:            c.CompanyID,
		Kind:                 c.Kind,
		Title:                c.Title,
		Rationale:            c.Rationale,
		ParentRevisionID:     c.ParentRevisionID,
		ParentDigest:         c.ParentDigest,
		ContentDigest:        contentDigest,
		Changes:              c.Changes,
		Formats:              c.Formats,
		Locales:              c.Locales,
		Feedback:             c.Feedback,
		ReviewedAssetDigests: c.ReviewedAssetDigests,
		Evaluation:           c.Evaluation,
		RollbackTarget:       c.RollbackTarget,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		panic("reportlearning: canonical proposal cannot marshal: " + err.Error())
	}
	return sha256Hex(raw)
}

// BindDigests computes and sets ContentDigest and ProposalDigest on p. It does
// not alter Evaluation.ContentDigest, so changing content without re-evaluating
// will still fail Validate.
func (p *Proposal) BindDigests() {
	if p == nil {
		return
	}
	p.ContentDigest = p.ComputeContentDigest()
	p.ProposalDigest = p.ComputeProposalDigest()
}

// VerifyDigests checks that ContentDigest, ProposalDigest and
// Evaluation.ContentDigest are all valid and mutually consistent.
func (p Proposal) VerifyDigests() error {
	if !isValidHexDigest(p.ContentDigest) {
		return fmt.Errorf("%w: invalid or missing content digest", ErrProposalDigestMismatch)
	}
	wantContent := p.ComputeContentDigest()
	if p.ContentDigest != wantContent {
		return fmt.Errorf("%w: content digest mismatch", ErrProposalDigestMismatch)
	}
	if p.Evaluation.ContentDigest != p.ContentDigest {
		return fmt.Errorf("%w: evaluation content digest does not match proposal content", ErrProposalDigestMismatch)
	}
	if !isValidHexDigest(p.ProposalDigest) {
		return fmt.Errorf("%w: invalid or missing proposal digest", ErrProposalDigestMismatch)
	}
	wantProposal := p.ComputeProposalDigest()
	if p.ProposalDigest != wantProposal {
		return fmt.Errorf("%w: proposal digest mismatch", ErrProposalDigestMismatch)
	}
	return nil
}

// validateCommon checks every Proposal invariant shared by a full proposal and
// an evaluation draft (everything except the evaluation reference and final
// digest binding).
func (p Proposal) validateCommon() error {
	if len(p.ID) > 512 || hasControlChars(p.ID) || strings.ContainsAny(p.ID, "\r\n\t") {
		return fmt.Errorf("%w: invalid review identifier", ErrProposalControlChars)
	}
	for _, note := range p.ValidationSummary {
		if len(note) > 1024 || strings.ContainsAny(note, "\r\n") {
			return ErrProposalControlChars
		}
		if err := ValidateDeclarativeText(note, false); err != nil {
			return err
		}
	}
	if p.CompanyID <= 0 {
		return ErrProposalInvalidAudience
	}
	if !ValidProposalKind(p.Kind) {
		return fmt.Errorf("%w: %q", ErrProposalInvalidKind, p.Kind)
	}
	if err := validateTitleAndRationale(p.Title, p.Rationale); err != nil {
		return err
	}
	if err := validateFormats(p.Formats); err != nil {
		return err
	}
	if err := validateLocales(p.Locales); err != nil {
		return err
	}
	if err := validateChanges(p.Kind, p.Changes); err != nil {
		return err
	}
	if err := validateParent(p.ParentRevisionID, p.ParentDigest); err != nil {
		return err
	}
	if err := validateFeedback(p.Feedback); err != nil {
		return err
	}
	if err := validateReviewedAssets(p.ReviewedAssetDigests); err != nil {
		return err
	}
	if err := validateRollbackTarget(p.RollbackTarget, p.ParentRevisionID, p.ParentDigest); err != nil {
		return err
	}
	return nil
}

// Validate checks every Phase 6 structural, safety, provenance, evaluation,
// rollback and digest-binding invariant on p.
func (p Proposal) Validate() error {
	for _, value := range []string{p.ID, p.Evaluation.SubjectIdentity, p.Evaluation.ReviewerIdentity, p.Evaluation.RubricRevision} {
		if len(value) > 512 || hasControlChars(value) || strings.ContainsAny(value, "\r\n\t") {
			return fmt.Errorf("%w: invalid review identifier", ErrProposalControlChars)
		}
	}
	if err := p.validateCommon(); err != nil {
		return err
	}
	if err := validateEvaluationRef(p.Evaluation); err != nil {
		return err
	}
	return p.VerifyDigests()
}

func validateTitleAndRationale(title, rationale string) error {
	if title != "" {
		if utf8.RuneCountInString(title) > maxProposalTitleRunes {
			return fmt.Errorf("%w: title exceeds %d runes", ErrProposalMissingRationale, maxProposalTitleRunes)
		}
		if err := ValidateDeclarativeText(title, false); err != nil {
			return err
		}
	}
	trimmed := strings.TrimSpace(rationale)
	if trimmed == "" {
		return ErrProposalMissingRationale
	}
	if utf8.RuneCountInString(trimmed) > maxProposalRationaleRunes {
		return fmt.Errorf("%w: rationale exceeds %d runes", ErrProposalMissingRationale, maxProposalRationaleRunes)
	}
	return ValidateDeclarativeText(trimmed, false)
}

func validateFormats(formats []string) error {
	if len(formats) == 0 {
		return fmt.Errorf("%w: at least one affected format is required", ErrProposalInvalidFormat)
	}
	seen := make(map[string]bool, len(formats))
	for _, f := range formats {
		normFmt := NormalizeReportFormat(f)
		if normFmt == "" {
			return fmt.Errorf("%w: %q", ErrProposalInvalidFormat, f)
		}
		if seen[normFmt] {
			return fmt.Errorf("%w: duplicate format %q", ErrProposalInvalidFormat, normFmt)
		}
		seen[normFmt] = true
	}
	return nil
}

func validateLocales(locales []string) error {
	if len(locales) == 0 {
		return fmt.Errorf("%w: at least one affected locale is required", ErrProposalInvalidLocale)
	}
	seen := make(map[string]bool, len(locales))
	for _, loc := range locales {
		if !ValidProposalLocale(loc) {
			return fmt.Errorf("%w: %q", ErrProposalInvalidLocale, loc)
		}
		if seen[loc] {
			return fmt.Errorf("%w: duplicate locale %q", ErrProposalInvalidLocale, loc)
		}
		seen[loc] = true
	}
	return nil
}

func validateChanges(kind ProposalKind, changes []ProposalChange) error {
	if len(changes) == 0 {
		return ErrProposalEmptyDiff
	}
	allowRefURLs := kind == ProposalKindReferences
	seenTargets := make(map[string]bool, len(changes))
	for _, c := range changes {
		if err := ValidateDeclarativeTarget(c.Target); err != nil {
			return err
		}
		if seenTargets[c.Target] {
			return fmt.Errorf("%w: duplicate target %q", ErrProposalInvalidAsset, c.Target)
		}
		seenTargets[c.Target] = true

		if c.Section != "" && !db.ValidMemorySection(c.Section) {
			return fmt.Errorf("%w: unknown section %q", ErrProposalInvalidAsset, c.Section)
		}
		if c.Locale != "" && !ValidProposalLocale(c.Locale) {
			return fmt.Errorf("%w: %q", ErrProposalInvalidLocale, c.Locale)
		}
		if c.Before == "" && c.After == "" {
			return fmt.Errorf("%w: %q has neither before nor after content", ErrProposalEmptyDiff, c.Target)
		}
		if c.Before == c.After {
			return fmt.Errorf("%w: %q has identical before and after content", ErrProposalEmptyDiff, c.Target)
		}
		if utf8.RuneCountInString(c.Before) > maxProposalChangeRunes || utf8.RuneCountInString(c.After) > maxProposalChangeRunes {
			return fmt.Errorf("%w: %q exceeds %d runes", ErrProposalEmptyDiff, c.Target, maxProposalChangeRunes)
		}
		for _, text := range []string{c.Before, c.After} {
			if text != "" {
				if err := ValidateDeclarativeText(text, allowRefURLs); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func validateParent(parentID *int64, parentDigest string) error {
	if parentID == nil {
		if parentDigest != "" {
			return fmt.Errorf("%w: parent digest set without parent revision id", ErrProposalInvalidParent)
		}
		return nil
	}
	if *parentID <= 0 {
		return fmt.Errorf("%w: parent revision id must be positive", ErrProposalInvalidParent)
	}
	if !isValidHexDigest(parentDigest) {
		return fmt.Errorf("%w: parent digest must be 64 lowercase hex characters", ErrProposalInvalidParent)
	}
	return nil
}

func validateFeedback(items []ProposalFeedback) error {
	if len(items) == 0 {
		return ErrProposalMissingFeedback
	}
	seen := make(map[int64]bool, len(items))
	for _, f := range items {
		if f.ID <= 0 {
			return fmt.Errorf("%w: feedback id must be positive", ErrProposalMissingFeedback)
		}
		if seen[f.ID] {
			return fmt.Errorf("%w: duplicate feedback id %d", ErrProposalMissingFeedback, f.ID)
		}
		seen[f.ID] = true
		if f.SnapshotID < 0 {
			return fmt.Errorf("%w: negative snapshot id for feedback %d", ErrProposalMissingFeedback, f.ID)
		}
		if f.Category != "" && !db.ValidFeedbackCategory(f.Category) {
			return fmt.Errorf("%w: unknown feedback category %q", ErrProposalMissingFeedback, f.Category)
		}
		if f.Summary != "" {
			if utf8.RuneCountInString(f.Summary) > maxFeedbackSummaryRunes {
				return fmt.Errorf("%w: feedback %d summary exceeds %d runes", ErrProposalMissingFeedback, f.ID, maxFeedbackSummaryRunes)
			}
			if err := ValidateDeclarativeText(f.Summary, false); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateReviewedAssets(assets map[string]string) error {
	if len(assets) == 0 {
		return fmt.Errorf("%w: at least one reviewed asset digest is required", ErrProposalInvalidAsset)
	}
	for assetPath, digest := range assets {
		if err := ValidateDeclarativeTarget(assetPath); err != nil {
			return err
		}
		if !isValidHexDigest(digest) {
			return fmt.Errorf("%w: asset %q digest must be 64 lowercase hex characters", ErrProposalInvalidAsset, assetPath)
		}
	}
	return nil
}

func validateEvaluationRef(eval EvaluationRef) error {
	if eval.EvaluationID <= 0 {
		return ErrProposalMissingEvaluation
	}
	if eval.BaselineEvalID < 0 {
		return fmt.Errorf("%w: negative baseline evaluation id", ErrProposalEvaluationFailed)
	}
	if !isValidHexDigest(eval.ContentDigest) {
		return fmt.Errorf("%w: evaluation content digest must be 64 lowercase hex characters", ErrProposalDigestMismatch)
	}
	if strings.TrimSpace(eval.RubricRevision) == "" {
		return fmt.Errorf("%w: missing rubric revision", ErrProposalEvaluationFailed)
	}
	sub := strings.TrimSpace(eval.SubjectIdentity)
	rev := strings.TrimSpace(eval.ReviewerIdentity)
	if sub == "" || rev == "" {
		return fmt.Errorf("%w: missing subject or reviewer identity", ErrProposalEvaluationFailed)
	}
	if sub == rev {
		return fmt.Errorf("%w: self-review is forbidden", ErrProposalEvaluationFailed)
	}
	if eval.Calibration != db.EvaluationCalibrationPassed {
		return fmt.Errorf("%w: calibration %q is not passed", ErrProposalEvaluationFailed, eval.Calibration)
	}
	if eval.Status != db.EvaluationStatusScored {
		return fmt.Errorf("%w: status %q is not scored", ErrProposalEvaluationFailed, eval.Status)
	}
	if !eval.HardGatesPassed {
		return fmt.Errorf("%w: hard gates did not pass", ErrProposalEvaluationFailed)
	}
	return nil
}

func validateRollbackTarget(rt RollbackTarget, parentID *int64, parentDigest string) error {
	hasReleaseRef := strings.TrimSpace(rt.ReleaseRef) != ""
	if rt.RevisionID < 0 || (rt.RevisionID == 0 && !hasReleaseRef) {
		return ErrProposalMissingRollback
	}
	if !isValidHexDigest(rt.ContentDigest) {
		return fmt.Errorf("%w: rollback content digest must be 64 lowercase hex characters", ErrProposalMissingRollback)
	}
	if rt.BundleDigest != "" && !isValidHexDigest(rt.BundleDigest) {
		return fmt.Errorf("%w: rollback bundle digest must be 64 lowercase hex characters", ErrProposalMissingRollback)
	}
	if hasReleaseRef {
		if err := ValidateDeclarativeText(rt.ReleaseRef, false); err != nil {
			return err
		}
	}
	if parentID != nil && rt.RevisionID == *parentID && rt.ContentDigest != parentDigest {
		return fmt.Errorf("%w: rollback digest disagrees with parent revision %d", ErrProposalRollbackMismatch, *parentID)
	}
	return nil
}

// AssetMismatch records one reviewed asset whose observed digest differed from
// the digest bound on the proposal (§9).
type AssetMismatch struct {
	Asset    string `json:"asset"`
	Expected string `json:"expected"`
	Observed string `json:"observed"`
}

// AssetIntegrityReport summarizes an asset-digest verification pass without
// mutating state.
type AssetIntegrityReport struct {
	Missing    []string        `json:"missing,omitempty"`
	Mismatched []AssetMismatch `json:"mismatched,omitempty"`
}

// Valid reports whether every reviewed asset was present and matched its digest.
func (r AssetIntegrityReport) Valid() bool {
	return len(r.Missing) == 0 && len(r.Mismatched) == 0
}

// Err returns ErrProposalAssetDigestMismatch when any reviewed asset is missing
// or mismatched, or nil when all match.
func (r AssetIntegrityReport) Err() error {
	if r.Valid() {
		return nil
	}
	return fmt.Errorf("%w: %d missing, %d mismatched", ErrProposalAssetDigestMismatch, len(r.Missing), len(r.Mismatched))
}

// VerifyReviewedAssets compares p.ReviewedAssetDigests against observed asset
// digests deterministically in sorted asset-path order (§9).
func (p Proposal) VerifyReviewedAssets(observed map[string]string) AssetIntegrityReport {
	keys := make([]string, 0, len(p.ReviewedAssetDigests))
	for k := range p.ReviewedAssetDigests {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var report AssetIntegrityReport
	for _, k := range keys {
		want := p.ReviewedAssetDigests[k]
		got, ok := observed[k]
		if !ok {
			report.Missing = append(report.Missing, k)
			continue
		}
		if got != want {
			report.Mismatched = append(report.Mismatched, AssetMismatch{
				Asset:    k,
				Expected: want,
				Observed: got,
			})
		}
	}
	return report
}

// VerifyRollbackTarget checks that the proposal's rollback target is valid and
// matches observedTargetDigest (§§ 9, 13).
func (p Proposal) VerifyRollbackTarget(observedTargetDigest string) error {
	if err := validateRollbackTarget(p.RollbackTarget, p.ParentRevisionID, p.ParentDigest); err != nil {
		return err
	}
	if observedTargetDigest != p.RollbackTarget.ContentDigest {
		return fmt.Errorf("%w: expected %s, got %s",
			ErrProposalRollbackMismatch, p.RollbackTarget.ContentDigest, observedTargetDigest)
	}
	return nil
}

// DiffStats counts changed targets and line insertions/deletions across a diff.
type DiffStats struct {
	FilesChanged int `json:"files_changed"`
	Additions    int `json:"additions"`
	Deletions    int `json:"deletions"`
}

// ChangeDiff holds the human-readable unified diff for one ProposalChange.
type ChangeDiff struct {
	Target    string `json:"target"`
	Operation string `json:"operation"` // "add" | "modify" | "remove"
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	Unified   string `json:"unified"`
}

// ProposalDiff holds the structured diff summary and full human-readable text
// rendered for Phase 6 owner review.
type ProposalDiff struct {
	Summary string       `json:"summary"`
	Stats   DiffStats    `json:"stats"`
	Changes []ChangeDiff `json:"changes"`
	Text    string       `json:"text"`
}

// UnifiedDiff computes a deterministic line-based unified diff between before
// and after for target, using up to 3 lines of surrounding context per hunk.
func UnifiedDiff(target, before, after string) ChangeDiff {
	op := "modify"
	switch {
	case before == "" && after != "":
		op = "add"
	case before != "" && after == "":
		op = "remove"
	}

	oldLines := splitDiffLines(before)
	newLines := splitDiffLines(after)
	ops := diffLineOps(oldLines, newLines)

	var adds, dels int
	for _, o := range ops {
		switch o.kind {
		case '+':
			adds++
		case '-':
			dels++
		}
	}

	oldHeader := "a/" + target
	newHeader := "b/" + target
	if before == "" {
		oldHeader = "/dev/null"
	}
	if after == "" {
		newHeader = "/dev/null"
	}

	var b strings.Builder
	fmt.Fprintf(&b, "--- %s\n", oldHeader)
	fmt.Fprintf(&b, "+++ %s\n", newHeader)
	writeUnifiedHunks(&b, ops, diffContextLines)

	return ChangeDiff{
		Target:    target,
		Operation: op,
		Additions: adds,
		Deletions: dels,
		Unified:   strings.TrimRight(b.String(), "\n"),
	}
}

type lineOp struct {
	kind byte // ' ', '-', '+'
	text string
	oldN int // 1-based line number in old (0 if '+')
	newN int // 1-based line number in new (0 if '-')
}

func splitDiffLines(s string) []string {
	if s == "" {
		return nil
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return []string{""}
	}
	return strings.Split(s, "\n")
}

// diffLineOps computes an exact LCS-based edit script from oldLines to newLines.
func diffLineOps(oldLines, newLines []string) []lineOp {
	m, n := len(oldLines), len(newLines)
	dp := make([][]int, m+1)
	for i := range dp {
		dp[i] = make([]int, n+1)
	}
	for i := m - 1; i >= 0; i-- {
		for j := n - 1; j >= 0; j-- {
			if oldLines[i] == newLines[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}

	ops := make([]lineOp, 0, m+n)
	i, j := 0, 0
	for i < m && j < n {
		switch {
		case oldLines[i] == newLines[j]:
			ops = append(ops, lineOp{kind: ' ', text: oldLines[i], oldN: i + 1, newN: j + 1})
			i++
			j++
		case dp[i+1][j] >= dp[i][j+1]:
			ops = append(ops, lineOp{kind: '-', text: oldLines[i], oldN: i + 1})
			i++
		default:
			ops = append(ops, lineOp{kind: '+', text: newLines[j], newN: j + 1})
			j++
		}
	}
	for i < m {
		ops = append(ops, lineOp{kind: '-', text: oldLines[i], oldN: i + 1})
		i++
	}
	for j < n {
		ops = append(ops, lineOp{kind: '+', text: newLines[j], newN: j + 1})
		j++
	}
	return ops
}

func writeUnifiedHunks(b *strings.Builder, ops []lineOp, ctx int) {
	type span struct{ start, end int }
	var hunks []span
	for idx, o := range ops {
		if o.kind == ' ' {
			continue
		}
		s := max(0, idx-ctx)
		e := min(len(ops), idx+ctx+1)
		if len(hunks) > 0 && s <= hunks[len(hunks)-1].end {
			hunks[len(hunks)-1].end = e
		} else {
			hunks = append(hunks, span{start: s, end: e})
		}
	}

	for _, h := range hunks {
		slice := ops[h.start:h.end]
		oldStart, oldCount := 0, 0
		newStart, newCount := 0, 0
		for _, o := range slice {
			if o.kind != '+' {
				if oldStart == 0 {
					oldStart = o.oldN
				}
				oldCount++
			}
			if o.kind != '-' {
				if newStart == 0 {
					newStart = o.newN
				}
				newCount++
			}
		}
		// Unified diff uses start=0 when count is 0 (pure add or pure remove),
		// otherwise 1-based start line. When a pure addition occurs after
		// existing context, oldStart is already set; when oldCount==0, anchor it.
		if oldCount == 0 && oldStart == 0 {
			oldStart = prevOldLine(ops, h.start)
		}
		if newCount == 0 && newStart == 0 {
			newStart = prevNewLine(ops, h.start)
		}
		fmt.Fprintf(b, "@@ -%s +%s @@\n", formatHunkRange(oldStart, oldCount), formatHunkRange(newStart, newCount))
		for _, o := range slice {
			b.WriteByte(o.kind)
			b.WriteString(o.text)
			b.WriteByte('\n')
		}
	}
}

func prevOldLine(ops []lineOp, beforeIdx int) int {
	for i := beforeIdx - 1; i >= 0; i-- {
		if ops[i].oldN > 0 {
			return ops[i].oldN
		}
	}
	return 0
}

func prevNewLine(ops []lineOp, beforeIdx int) int {
	for i := beforeIdx - 1; i >= 0; i-- {
		if ops[i].newN > 0 {
			return ops[i].newN
		}
	}
	return 0
}

func formatHunkRange(start, count int) string {
	if count == 1 {
		return strconv.Itoa(start)
	}
	return strconv.Itoa(start) + "," + strconv.Itoa(count)
}

// BuildDiff validates p and renders both structured ChangeDiffs and the full
// human-readable Phase 6 review diff. Tampered or invalid proposals fail closed.
func (p Proposal) BuildDiff() (ProposalDiff, error) {
	if err := p.Validate(); err != nil {
		return ProposalDiff{}, err
	}

	c := p.canonicalizedCopy()
	sort.Strings(c.Formats)
	sort.Strings(c.Locales)

	changes := make([]ChangeDiff, 0, len(c.Changes))
	var stats DiffStats
	for _, ch := range c.Changes {
		cd := UnifiedDiff(ch.Target, ch.Before, ch.After)
		changes = append(changes, cd)
		stats.FilesChanged++
		stats.Additions += cd.Additions
		stats.Deletions += cd.Deletions
	}

	summary := fmt.Sprintf("%d target(s) changed, +%d/-%d line(s)",
		stats.FilesChanged, stats.Additions, stats.Deletions)

	var b strings.Builder
	title := c.Title
	if title == "" {
		title = string(c.Kind)
	}
	fmt.Fprintf(&b, "Proposal: %s\n", title)
	if c.ID != "" {
		fmt.Fprintf(&b, "ID: %s\n", c.ID)
	}
	fmt.Fprintf(&b, "Audience: company=%d\n", c.CompanyID)
	fmt.Fprintf(&b, "Kind: %s\n", c.Kind)
	fmt.Fprintf(&b, "Content-Digest: %s\n", c.ContentDigest)
	fmt.Fprintf(&b, "Proposal-Digest: %s\n", c.ProposalDigest)

	if c.ParentRevisionID != nil {
		fmt.Fprintf(&b, "Parent-Revision: %d (%s)\n", *c.ParentRevisionID, c.ParentDigest)
	} else {
		b.WriteString("Parent-Revision: none (baseline)\n")
	}

	fmt.Fprintf(&b, "Rollback-Target: %s\n", formatRollbackTarget(c.RollbackTarget))
	fmt.Fprintf(&b, "Formats: %s\n", strings.Join(c.Formats, ", "))
	fmt.Fprintf(&b, "Locales: %s\n", strings.Join(c.Locales, ", "))
	fmt.Fprintf(&b, "Rationale: %s\n", c.Rationale)

	b.WriteString("Supporting-Feedback:\n")
	for _, fb := range c.Feedback {
		fmt.Fprintf(&b, "  - feedback#%d", fb.ID)
		if fb.SnapshotID > 0 {
			fmt.Fprintf(&b, " snapshot=%d", fb.SnapshotID)
		}
		if fb.Category != "" {
			fmt.Fprintf(&b, " category=%s", fb.Category)
		}
		if fb.Summary != "" {
			fmt.Fprintf(&b, " summary=%q", fb.Summary)
		}
		b.WriteByte('\n')
	}

	b.WriteString("Reviewed-Assets:\n")
	assetKeys := make([]string, 0, len(c.ReviewedAssetDigests))
	for k := range c.ReviewedAssetDigests {
		assetKeys = append(assetKeys, k)
	}
	sort.Strings(assetKeys)
	for _, k := range assetKeys {
		fmt.Fprintf(&b, "  - %s: %s\n", k, c.ReviewedAssetDigests[k])
	}

	fmt.Fprintf(&b, "Evaluation: id=%d", c.Evaluation.EvaluationID)
	if c.Evaluation.BaselineEvalID > 0 {
		fmt.Fprintf(&b, " baseline=%d", c.Evaluation.BaselineEvalID)
	}
	fmt.Fprintf(&b, " rubric=%s subject=%s reviewer=%s calibration=%s status=%s hard_gates=%t digest=%s\n",
		c.Evaluation.RubricRevision,
		c.Evaluation.SubjectIdentity,
		c.Evaluation.ReviewerIdentity,
		c.Evaluation.Calibration,
		c.Evaluation.Status,
		c.Evaluation.HardGatesPassed,
		c.Evaluation.ContentDigest,
	)

	if len(c.ValidationSummary) > 0 {
		b.WriteString("Validation-Checks:\n")
		for _, vs := range c.ValidationSummary {
			fmt.Fprintf(&b, "  - %s\n", vs)
		}
	}

	fmt.Fprintf(&b, "Diff-Summary: %s\n", summary)
	for _, cd := range changes {
		b.WriteByte('\n')
		b.WriteString(cd.Unified)
		b.WriteByte('\n')
	}

	return ProposalDiff{
		Summary: summary,
		Stats:   stats,
		Changes: changes,
		Text:    strings.TrimRight(b.String(), "\n"),
	}, nil
}

// RenderDiff returns the human-readable review diff text for p, failing
// closed if p fails validation or digest verification.
func (p Proposal) RenderDiff() (string, error) {
	d, err := p.BuildDiff()
	if err != nil {
		return "", err
	}
	return d.Text, nil
}

func formatRollbackTarget(rt RollbackTarget) string {
	var parts []string
	if rt.RevisionID > 0 {
		parts = append(parts, fmt.Sprintf("revision=%d", rt.RevisionID))
	}
	if rt.ReleaseRef != "" {
		parts = append(parts, fmt.Sprintf("release=%s", rt.ReleaseRef))
	}
	parts = append(parts, fmt.Sprintf("content_digest=%s", rt.ContentDigest))
	if rt.BundleDigest != "" {
		parts = append(parts, fmt.Sprintf("bundle_digest=%s", rt.BundleDigest))
	}
	return strings.Join(parts, " ")
}
