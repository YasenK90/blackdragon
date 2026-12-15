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
	ModelConfigID     string             `json:"model_config_id,omitempty"`
	EvidenceDigest    string             `json:"evidence_digest,omitempty"`
}

// Digest is the stable SHA-256 of the bundle: encoding/json emits object keys in
// sorted order and this method sorts the slices, so two bundles with the same
// content digest identically regardless of how they were populated. A change to
// any recorded input changes the digest.
func (b *Bundle) Digest() string {
	if b == nil {
		return ""
	}
	c := *b
	c.TemplateDigests = sortedDigests(c.TemplateDigests)
	c.FallbackDecisions = append([]FallbackDecision(nil), c.FallbackDecisions...)
	sort.Slice(c.FallbackDecisions, func(i, j int) bool { return c.FallbackDecisions[i].File < c.FallbackDecisions[j].File })
	c.MemoryRevisionIDs = append([]int64(nil), c.MemoryRevisionIDs...)
	sort.Slice(c.MemoryRevisionIDs, func(i, j int) bool { return c.MemoryRevisionIDs[i] < c.MemoryRevisionIDs[j] })
	raw, err := json.Marshal(&c)
	if err != nil {
		return "" // Bundle is plain data; marshalling cannot fail unless a field is added that can
	}
	return contentDigest(raw)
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
func ResolveGenInput(in *GenInput) {
	if in == nil {
		return
	}
	b, sc := ResolveBundle(in.SkillDir, in.Locale, in.BundleMemoryIDs())
	in.Bundle, in.resolved = b, sc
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
// resolved content and the Bundle describing exactly what was read. The returned
// skillContent is what the caller must render from — resolving again after a
// file edit yields different content and a different digest.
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
