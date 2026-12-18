package report

// Reporting snapshot inputs. A Bundle is the resolved set of inputs that
// produced one report: which skill files were read (and which fell back to the
// built-in defaults), the locale, and — once learned guidance exists — the
// memory revisions selected for the generation. It is frozen once per
// generation so a mid-job edit cannot mix two versions into one report, and its
// digest identifies the inputs a stored report was built from.
//
// Nothing here consumes learned guidance yet: MemoryRevisionIDs is recorded but
// always empty until a later phase resolves approved revisions. The bundle only
// makes the inputs inspectable and reproducible.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// BundleSchemaVersion is the version of the Bundle JSON shape. Bump it when a
// field's meaning changes so a stored digest is never read under new rules.
const BundleSchemaVersion = 1

// FallbackDecision records which content one reporting file resolved to: the
// editable file on disk, or the built-in Go default. Reason explains a built-in
// fallback ("missing", "unparseable", "no_skill_dir"); it is empty for a file
// read from disk.
type FallbackDecision struct {
	File   string `json:"file"`   // skill-relative path, e.g. skeleton/en-US/tools.json
	Source string `json:"source"` // "file" | "builtin"
	Reason string `json:"reason,omitempty"`
	Digest string `json:"digest,omitempty"` // SHA-256 hex of the file when Source is "file"
}

// Bundle is one generation's resolved reporting inputs.
type Bundle struct {
	SchemaVersion     int                `json:"schema_version"`
	Revision          string             `json:"revision,omitempty"` // application revision, when known
	Locale            string             `json:"locale"`
	TemplateDigests   map[string]string  `json:"template_digests,omitempty"` // file → SHA-256
	FallbackDecisions []FallbackDecision `json:"fallback_decisions,omitempty"`
	MemoryRevisionIDs []int64            `json:"memory_revision_ids,omitempty"`
	FindingIDs        []int64            `json:"finding_ids,omitempty"`
	ModelConfigID     string             `json:"model_config_id,omitempty"`
	EvidenceDigest    string             `json:"evidence_digest,omitempty"`
	OutputDigest      string             `json:"output_digest,omitempty"` // the written artifact, set after rendering
	// AppliedProposalDigest and AppliedPresentationTargets record the one
	// owner-approved reporting revision whose presentation-only changes shaped
	// this generation, and exactly which frozen files it rewrote. Both are
	// empty when the report rendered from baseline content, so a baseline digest
	// is unchanged by this field's existence.
	AppliedProposalDigest      string   `json:"applied_proposal_digest,omitempty"`
	AppliedAssetBundleDigest   string   `json:"applied_asset_bundle_digest,omitempty"`
	AppliedPresentationTargets []string `json:"applied_presentation_targets,omitempty"`
}

// Digest is the stable SHA-256 of the bundle: encoding/json emits object keys in
// sorted order and this method sorts the slices, so two bundles with the same
// content digest identically regardless of how they were populated. A change to
// any recorded input changes the digest.
func (b *Bundle) Digest() string {
	raw, err := b.CanonicalJSON()
	if err != nil {
		// Bundle is plain data: marshalling can only fail if a field is added
		// that cannot marshal. Returning "" would violate the bundle_digest
		// CHECK and silently lose the snapshot, so a future schema change is
		// caught here instead.
		panic("report: bundle cannot be marshalled for its digest: " + err.Error())
	}
	return contentDigest(raw)
}

// CanonicalJSON is the byte sequence Digest hashes and the caller stores. Maps
// are copied (encoding/json already emits object keys sorted) and the unordered
// slices are sorted, so two bundles with the same content produce the same
// bytes regardless of how they were populated. FindingIDs keeps its order
// because a ?finding_ids= selection order is part of the report. Storing these
// exact bytes is what makes the digest reproducible from the row.
func (b *Bundle) CanonicalJSON() ([]byte, error) {
	if b == nil {
		return nil, nil
	}
	c := *b
	c.TemplateDigests = sortedDigests(c.TemplateDigests)
	c.FallbackDecisions = append([]FallbackDecision(nil), c.FallbackDecisions...)
	sort.Slice(c.FallbackDecisions, func(i, j int) bool { return c.FallbackDecisions[i].File < c.FallbackDecisions[j].File })
	c.MemoryRevisionIDs = append([]int64(nil), c.MemoryRevisionIDs...)
	sort.Slice(c.MemoryRevisionIDs, func(i, j int) bool { return c.MemoryRevisionIDs[i] < c.MemoryRevisionIDs[j] })
	c.AppliedPresentationTargets = append([]string(nil), c.AppliedPresentationTargets...)
	sort.Strings(c.AppliedPresentationTargets)
	c.FindingIDs = append([]int64(nil), c.FindingIDs...)
	return json.Marshal(&c)
}

func sortedDigests(m map[string]string) map[string]string {
	if m == nil {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// contentDigest is the hex SHA-256 of b — the one hash format this package uses
// for reporting content, so a stored digest and a freshly computed one compare
// directly.
func contentDigest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// reportingFile is one file the loader may read, relative to
// <skillDir>/report-generation/.
type reportingFile struct {
	rel  string // with a %s for the locale where applicable
	kind string // parser to apply
}

// reportingFiles lists every file the loader reads, in a fixed order. This is
// the single list both the tracked resolver and the plain loader iterate, so the
// bundle can never describe a file the loader did not consider.
var reportingFiles = []reportingFile{
	{"skeleton/%s/methodology.json", "methodology"},
	{"skeleton/%s/tools.json", "list"},
	{"skeleton/%s/standards.json", "strings"},
	{"skeleton/%s/checklist.json", "checklist"},
	{"skeleton/%s/personnel.json", "personnel"},
	{"prompts/report-level.tmpl", "prompt_report_level"},
	{"prompts/vuln-narrative.tmpl", "prompt_vuln"},
}

// ResolveGenInput freezes one generation's reporting inputs on in: it resolves
// the skill content once, attaches the Bundle describing it, and keeps that
// content so BuildDoc renders from exactly what the bundle recorded. Call it
// before generation starts; a later file edit then applies to the next job.
//
// The bundle records every input the deliverable depends on: the locale and
// skill files, the model configuration id, and the evidence — the ordered
// finding ids with a digest of each finding's reported content. Two generations
// that differ in any of these get different digests.
func ResolveGenInput(in *GenInput) {
	if in == nil {
		return
	}
	loc := normLocale(in.Locale)
	b, sc := ResolveBundle(in.SkillDir, loc, in.BundleMemoryIDs())
	b.ModelConfigID = in.modelConfigID
	b.Revision = in.appRevision
	ids, evidenceDigest := evidenceManifest(in.Findings)
	b.FindingIDs = ids
	b.EvidenceDigest = evidenceDigest
	in.Bundle, in.resolved = b, sc
}

// evidenceManifest is the ordered list of finding ids actually included and a
// digest of the content each one contributes to the report. A regeneration over
// different findings, or one whose finding text changed, produces a different
// evidence digest; the digest is over the same canonical form Digest uses.
func evidenceManifest(findings []FindingInput) ([]int64, string) {
	ids := make([]int64, 0, len(findings))
	parts := make([]string, 0, len(findings))
	for _, f := range findings {
		ids = append(ids, f.FindingID)
		// Only what the report consumes: the identity and the recorded content,
		// not the whole input struct.
		parts = append(parts, strings.Join([]string{
			strconv.FormatInt(f.FindingID, 10),
			f.VulnClass, f.Severity, f.Summary, f.PoC,
			string(f.Reproduction),
			f.Transcript,
			enrichmentIdentity(f.Enrichment),
		}, "\x00"))
	}
	if len(parts) == 0 {
		return ids, contentDigest(nil)
	}
	return ids, contentDigest([]byte(strings.Join(parts, "\x1e")))
}

// enrichmentIdentity is the part of the reused persisted enrichment that ends
// up in the report. It is part of the evidence digest because the report's
// per-finding prose comes from it.
func enrichmentIdentity(e *Enrichment) string {
	if e == nil {
		return ""
	}
	return strings.Join([]string{
		e.Title, e.Target, e.Module, e.CVSSVector,
		strconv.FormatFloat(e.CVSSScore, 'f', -1, 64),
		strings.Join(e.Description, "\x1f"),
		strings.Join(e.RiskAnalysis, "\x1f"),
		strings.Join(e.Remediation, "\x1f"),
	}, "\x00")
}

// SetModelConfigID records which report-role profile this generation used.
// Empty means no profile (skeleton prose only) — a recorded state, not an
// omission.
func (in *GenInput) SetModelConfigID(id string) {
	if in == nil {
		return
	}
	in.modelConfigID = id
}

// AppRevision is the application build that generated the report. The job sets
// it before resolving so the bundle records it.
func (in *GenInput) AppRevision() string {
	if in == nil {
		return ""
	}
	return in.appRevision
}

// SetAppRevision records the generating application revision.
func (in *GenInput) SetAppRevision(rev string) {
	if in == nil {
		return
	}
	in.appRevision = rev
}

// BundleMemoryIDs is the set of approved memory revisions this generation may
// consume. Always empty in Phases 0-1 (retrieval does not exist yet); it is the
// one place that list will come from when it does.
func (in *GenInput) BundleMemoryIDs() []int64 {
	if in == nil {
		return nil
	}
	return in.memoryIDs
}

// SetBundleMemoryIDs records the approved revisions selected for this
// generation. Empty by default; later phases populate it from retrieval.
func (in *GenInput) SetBundleMemoryIDs(ids []int64) {
	if in == nil {
		return
	}
	in.memoryIDs = append([]int64(nil), ids...)
}

// ResolveBundle reads the reporting files once for one generation, returning the
// resolved content and the Bundle describing exactly what was read.
//
// Callers that render should use ResolveGenInput instead: it pairs the bundle
// with the content so BuildDoc renders from the same bytes the bundle records.
// This lower-level form exists for tests and for code that only needs the
// manifest; the returned skillContent is deliberately unexported so it cannot
// be detached from its bundle.
//
// Resolving again after a file edit yields different content and a different
// digest.
func ResolveBundle(skillDir, locale string, memIDs []int64) (*Bundle, *skillContent) {
	sc, decisions := loadSkillContentTracked(skillDir, locale)
	b := &Bundle{
		SchemaVersion:     BundleSchemaVersion,
		Locale:            normLocale(locale),
		FallbackDecisions: decisions,
		MemoryRevisionIDs: append([]int64(nil), memIDs...),
	}
	for _, d := range decisions {
		if d.Source == "file" {
			if b.TemplateDigests == nil {
				b.TemplateDigests = map[string]string{}
			}
			b.TemplateDigests[d.File] = d.Digest
		}
	}
	return b, sc
}

// loadSkillContentTracked is loadSkillContent plus the per-file decisions. It is
// the one implementation of reading and parsing the reporting files; the plain
// loader delegates here and discards the decisions, so behavior cannot drift
// between the two.
func loadSkillContentTracked(skillDir, locale string) (*skillContent, []FallbackDecision) {
	loc := normLocale(locale)
	sc := &skillContent{
		MethodologyIntro: methodologyIntro(loc),
		Methodology:      methodology(loc),
		Tools:            tools(loc),
		Standards:        standards(loc),
		Checklist:        checklist(loc),
		Personnel:        defaultPersonnel(loc),
	}
	decisions := make([]FallbackDecision, 0, len(reportingFiles))
	if strings.TrimSpace(skillDir) == "" {
		// No directory: every file is the built-in default.
		for _, f := range reportingFiles {
			decisions = append(decisions, FallbackDecision{File: fileRel(f.rel, loc), Source: "builtin", Reason: "no_skill_dir"})
		}
		return sc, decisions
	}
	base := filepath.Join(skillDir, reportSkillName)
	for _, f := range reportingFiles {
		rel := fileRel(f.rel, loc)
		path := filepath.Join(base, filepath.FromSlash(rel))
		dec := FallbackDecision{File: rel, Source: "builtin", Reason: "missing"}
		if body, err := os.ReadFile(path); err == nil {
			if applyReportingFile(sc, f.kind, body) {
				dec = FallbackDecision{File: rel, Source: "file", Digest: contentDigest(body)}
				if sc.raw == nil {
					sc.raw = map[string][]byte{}
				}
				sc.raw[rel] = body
			} else {
				dec.Reason = "unparseable"
			}
		}
		decisions = append(decisions, dec)
	}
	return sc, decisions
}

// fileRel renders a reportingFiles pattern for a locale.
func fileRel(pattern, loc string) string {
	return strings.Replace(pattern, "%s", loc, 1)
}

// applyReportingFile parses one file into sc using the same acceptance rule the
// original loader applied, returning false when the file must fall back to the
// built-in default.
func applyReportingFile(sc *skillContent, kind string, body []byte) bool {
	switch kind {
	case "methodology":
		var m struct {
			Intro  string `json:"intro"`
			Phases []kv   `json:"phases"`
		}
		if json.Unmarshal(body, &m) != nil || strings.TrimSpace(m.Intro) == "" || len(m.Phases) == 0 {
			return false
		}
		sc.MethodologyIntro, sc.Methodology = m.Intro, m.Phases
		return true
	case "list":
		var t []kv
		if json.Unmarshal(body, &t) != nil || len(t) == 0 {
			return false
		}
		sc.Tools = t
		return true
	case "strings":
		var s []string
		if json.Unmarshal(body, &s) != nil || len(s) == 0 {
			return false
		}
		sc.Standards = s
		return true
	case "checklist":
		var c []checklistItem
		if json.Unmarshal(body, &c) != nil || len(c) == 0 {
			return false
		}
		sc.Checklist = c
		return true
	case "personnel":
		var p []map[string]string
		if json.Unmarshal(body, &p) != nil || len(p) == 0 {
			return false
		}
		sc.Personnel = p
		return true
	case "prompt_report_level":
		sys, user, ok := splitPromptFile(body)
		if ok {
			sc.reportLevelSys, sc.reportLevelUser = sys, user
		}
		return ok
	case "prompt_vuln":
		sys, user, ok := splitPromptFile(body)
		if ok {
			sc.vulnSys, sc.vulnUser = sys, user
		}
		return ok
	}
	return false
}

// splitPromptFile parses a "system ===USER=== user" prompt body.
func splitPromptFile(body []byte) (sys, user string, ok bool) {
	parts := strings.SplitN(string(body), "===USER===", 2)
	if len(parts) != 2 {
		return "", "", false
	}
	return strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]), true
}
