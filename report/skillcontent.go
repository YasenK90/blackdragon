package report

// Editable report skill loader. The report skeleton (methodology / checklist /
// tools / standards / personnel) and the AI prompts live as editable files under
// <skillDir>/report-generation/ so they can be tuned in the Skills page without
// recompiling — the engine reads them on every generation. Any file that is
// missing or unparseable transparently falls back to the built-in Go defaults
// (defaults.go / reporti18n.go), so generation never hard-fails on a bad edit.
//
// Layout:
//   report-generation/
//     SKILL.md
//     prompts/report-level.tmpl      (system  ===USER===  user  — text/template)
//     prompts/vuln-narrative.tmpl
//     skeleton/<locale>/methodology.json   {intro, phases:[{name,desc}]}
//     skeleton/<locale>/checklist.json     [{category,name,desc}]
//     skeleton/<locale>/tools.json         [{name,desc}]
//     skeleton/<locale>/standards.json     ["..."]
//     skeleton/<locale>/personnel.json     [{name,role,contact}]

import (
	"bytes"
	"strings"
	"text/template"
)

const reportSkillName = "report-generation"

// skillContent is the resolved skeleton + prompt overrides for one generation.
type skillContent struct {
	MethodologyIntro string
	Methodology      []kv
	Tools            []kv
	Standards        []string
	Checklist        []checklistItem
	Personnel        []map[string]string
	// prompt template bodies (already split on ===USER===). Empty → built-in.
	reportLevelSys, reportLevelUser string
	vulnSys, vulnUser               string
	// raw holds the exact bytes of every file that parsed from disk, keyed by
	// the skill-relative path the bundle records. A built-in fallback has no
	// entry: there is no reviewed file to bind an approved change to.
	raw map[string][]byte
}

// loadSkillContent resolves the report skeleton + prompts for a locale, reading
// the editable skill files with a per-file fallback to the built-in defaults.
// skillDir is the platform skill root; "" → all built-in defaults.
func loadSkillContent(skillDir, locale string) *skillContent {
	// One implementation of reading + parsing (bundle.go's tracked resolver);
	// this loader only discards the per-file decisions.
	sc, _ := loadSkillContentTracked(skillDir, locale)
	return sc
}

// renderPrompt executes a text/template body with data; "" on empty/parse error
// so callers can detect "no override" and use the built-in prompt.
func renderPrompt(body string, data any) string {
	if strings.TrimSpace(body) == "" {
		return ""
	}
	t, err := template.New("p").Parse(body)
	if err != nil {
		return ""
	}
	var buf bytes.Buffer
	if t.Execute(&buf, data) != nil {
		return ""
	}
	return strings.TrimSpace(buf.String())
}
