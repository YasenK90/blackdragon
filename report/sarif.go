package report

// SARIF 2.1.0 writer, ported from strix/strix/report/sarif.py (structure only).
// SARIF is what GitHub code-scanning and most ASPM dashboards consume; the base
// had DOCX/MD/CSV/JSON but no SARIF.
//
// Shape: {version, $schema, runs:[{tool:{driver:{name,informationUri,rules[]}},
// results[]}]}. Each result carries ruleId, ruleIndex, level, message.text and
// at least one location. A finding with no code location is anchored to a
// synthetic SECURITY.md and flagged, never dropped.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	sarifVersion   = "2.1.0"
	sarifSchema    = "https://json.schemastore.org/sarif-2.1.0.json"
	sarifToolName  = "BlackDragon"
	sarifToolURI   = "https://github.com/blackdragon/blackdragon"
	sarifAnchorURI = "SECURITY.md"
)

// SARIFFinding is the input the SARIF writer needs from one finding.
type SARIFFinding struct {
	ID        int64
	VulnClass string
	Name      string
	Severity  string
	Summary   string
	Target    string // the affected URL/host, used for location + fingerprint
	CVSS      string // optional "0.0-10.0"; absent → derived from severity
}

// SARIFOptions configures the run.
type SARIFOptions struct {
	ToolVersion string
}

// SARIFLog is a SARIF 2.1.0 document.
type SARIFLog struct {
	Version string     `json:"version"`
	Schema  string     `json:"$schema"`
	Runs    []SARIFRun `json:"runs"`
}

// SARIFRun is one analysis run.
type SARIFRun struct {
	Tool       SARIFTool      `json:"tool"`
	Results    []SARIFResult  `json:"results"`
	Properties map[string]any `json:"properties,omitempty"`
}

type SARIFTool struct {
	Driver SARIFDriver `json:"driver"`
}

type SARIFDriver struct {
	Name           string      `json:"name"`
	InformationURI string      `json:"informationUri"`
	Version        string      `json:"version,omitempty"`
	Rules          []SARIFRule `json:"rules"`
}

type SARIFRule struct {
	ID               string         `json:"id"`
	Name             string         `json:"name,omitempty"`
	ShortDescription SARIFMessage   `json:"shortDescription"`
	Properties       map[string]any `json:"properties,omitempty"`
}

type SARIFResult struct {
	RuleID              string            `json:"ruleId"`
	RuleIndex           int               `json:"ruleIndex"`
	Level               string            `json:"level"`
	Message             SARIFMessage      `json:"message"`
	Locations           []SARIFLocation   `json:"locations"`
	PartialFingerprints map[string]string `json:"partialFingerprints,omitempty"`
	Properties          SARIFResultProps  `json:"properties"`
}

type SARIFMessage struct {
	Text string `json:"text"`
}

type SARIFLocation struct {
	PhysicalLocation SARIFPhysical `json:"physicalLocation"`
}

type SARIFPhysical struct {
	ArtifactLocation SARIFArtifact `json:"artifactLocation"`
}

type SARIFArtifact struct {
	URI string `json:"uri"`
}

// SARIFResultProps carries the flags a consumer reads without parsing the message.
type SARIFResultProps struct {
	SyntheticLocation bool   `json:"syntheticLocation,omitempty"`
	Severity          string `json:"severity,omitempty"`
}

// BuildSARIF builds a SARIF document from findings. An empty input yields a valid
// document with an empty results array.
func BuildSARIF(findings []SARIFFinding, opts SARIFOptions) SARIFLog {
	rules := make([]SARIFRule, 0)
	ruleIndex := map[string]int{}
	results := make([]SARIFResult, 0, len(findings))

	for _, f := range findings {
		ruleID := ruleIDFor(f)
		idx, ok := ruleIndex[ruleID]
		if !ok {
			idx = len(rules)
			ruleIndex[ruleID] = idx
			rules = append(rules, SARIFRule{
				ID:               ruleID,
				Name:             f.VulnClass,
				ShortDescription: SARIFMessage{Text: defaultRuleTitle(f.VulnClass)},
				Properties:       map[string]any{"security-severity": securitySeverity(f)},
			})
		}

		msg := f.Name
		if msg == "" {
			msg = f.VulnClass
		}
		if f.Summary != "" {
			msg = msg + "\n\n" + f.Summary
		}

		loc, synthetic := locationFor(f)
		results = append(results, SARIFResult{
			RuleID:    ruleID,
			RuleIndex: idx,
			Level:     levelFor(f.Severity),
			Message:   SARIFMessage{Text: msg},
			Locations: []SARIFLocation{loc},
			PartialFingerprints: map[string]string{
				"primaryLocationLineHash": fingerprint(f, synthetic),
			},
			Properties: SARIFResultProps{SyntheticLocation: synthetic, Severity: strings.ToLower(f.Severity)},
		})
	}

	driver := SARIFDriver{
		Name:           sarifToolName,
		InformationURI: sarifToolURI,
		Rules:          rules,
	}
	if opts.ToolVersion != "" {
		driver.Version = opts.ToolVersion
	}
	return SARIFLog{
		Version: sarifVersion,
		Schema:  sarifSchema,
		Runs:    []SARIFRun{{Tool: SARIFTool{Driver: driver}, Results: results}},
	}
}

// WriteSARIF renders the SARIF document to path (parent dirs created).
func WriteSARIF(path string, log SARIFLog) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(log, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// FromDBFindings maps the base's exported findings to SARIFFinding.
func FromDBFindings(rows []*DBFindingView) []SARIFFinding {
	out := make([]SARIFFinding, 0, len(rows))
	for _, r := range rows {
		out = append(out, SARIFFinding{
			ID:        r.ID,
			VulnClass: r.VulnClass,
			Name:      r.Name,
			Severity:  r.Severity,
			Summary:   r.Summary,
			Target:    r.Target,
		})
	}
	return out
}

// DBFindingView is the minimal view the SARIF writer maps from (decoupled from db).
type DBFindingView struct {
	ID        int64
	VulnClass string
	Name      string
	Severity  string
	Summary   string
	Target    string
}

func ruleIDFor(f SARIFFinding) string {
	c := strings.TrimSpace(f.VulnClass)
	if c == "" {
		c = "finding"
	}
	return "blackdragon/" + sanitizeID(c)
}

func defaultRuleTitle(class string) string {
	if class == "" {
		return "Security finding"
	}
	return class
}

func levelFor(severity string) string {
	switch strings.ToLower(strings.TrimSpace(severity)) {
	case "critical", "high":
		return "error"
	case "medium", "warning":
		return "warning"
	default:
		return "note"
	}
}

func securitySeverity(f SARIFFinding) string {
	if f.CVSS != "" {
		return f.CVSS
	}
	switch strings.ToLower(strings.TrimSpace(f.Severity)) {
	case "critical":
		return "9.5"
	case "high":
		return "8.0"
	case "medium":
		return "5.5"
	case "low":
		return "3.0"
	default:
		return "1.0"
	}
}

// locationFor returns a physical location. When the finding has no target, it is
// anchored to SECURITY.md and flagged synthetic (never dropped).
func locationFor(f SARIFFinding) (SARIFLocation, bool) {
	uri := strings.TrimSpace(f.Target)
	synthetic := uri == ""
	if synthetic {
		uri = sarifAnchorURI
	}
	return SARIFLocation{PhysicalLocation: SARIFPhysical{ArtifactLocation: SARIFArtifact{URI: uri}}}, synthetic
}

func fingerprint(f SARIFFinding, synthetic bool) string {
	h := sha256.New()
	// Identity: id + name so two findings of the same class (and same/empty
	// target) never share a fingerprint — GitHub would collapse them into one
	// alert. Class + target keep it stable across re-runs of the same finding.
	fmt.Fprintf(h, "%d\x00%s\x00%s\x00%s", f.ID, f.Name, f.VulnClass, f.Target)
	if synthetic {
		h.Write([]byte{1})
	}
	return hex.EncodeToString(h.Sum(nil))[:32]
}

func sanitizeID(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '/':
			b.WriteRune(r)
		case r >= 'A' && r <= 'Z':
			b.WriteRune(r + ('a' - 'A'))
		case r == ' ':
			b.WriteRune('-')
		}
	}
	if b.Len() == 0 {
		return "finding"
	}
	return b.String()
}
