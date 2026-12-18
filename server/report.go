package server

// Deliverable-grade report pipeline (ported from AntiFox under AGPL-3.0 and
// adapted to BlackDragon's findings-table model): async DOCX/Markdown generation
// layered on top of the existing Markdown quick-view. POST /generate kicks off
// generation, GET /status polls, GET /download serves the finished file. All
// per-task, in-memory; a panic in the builder can't wedge the job.
//
// Anti-fabrication rules carry over unchanged: the worker's in-situ structured
// reproduction (findings.reproduction) is authoritative and rendered verbatim;
// the AI writes prose only and is told to return "test_process":[]; every AI
// failure falls back to deterministic skeleton prose.

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/blackdragon/blackdragon/agent"
	"github.com/blackdragon/blackdragon/db"
	"github.com/blackdragon/blackdragon/report"
	"github.com/blackdragon/blackdragon/verify"
)

type reportJob struct {
	Status    string    `json:"status"` // generating | done | failed
	Filename  string    `json:"filename,omitempty"`
	Error     string    `json:"error,omitempty"`
	StartedAt time.Time `json:"started_at"`
	path      string    // absolute path (not serialized)
}

// reportLLMConfig resolves the report-role LLM config: the "reporter" agent's
// bound profile when one is set, else the globally active profile. nil = no
// usable profile — generation still succeeds with skeleton prose.
func (s *Server) reportLLMConfig() *agent.Config {
	cfg, _ := s.reportLLMConfigWithID()
	return cfg
}

// reportLLMConfigWithID is reportLLMConfig plus the profile id it resolved, so a
// generation can record which model configuration produced its prose in the
// snapshot bundle. A nil config means no usable profile (id 0).
func (s *Server) reportLLMConfigWithID() (*agent.Config, int64) {
	if id := s.effectiveProfileForAgent("reporter", nil); id != nil {
		if p, err := s.m.pg.ProfileByID(*id); err == nil && p != nil {
			return reportConfigFromProfile(p), p.ID
		}
	}
	if p, err := s.m.pg.ActiveProfile(); err == nil && p != nil {
		return reportConfigFromProfile(p), p.ID
	}
	return nil, 0
}

func reportConfigFromProfile(p *db.LLMProfile) *agent.Config {
	cfg := agent.ConfigFrom(p.Format, p.Model, p.BaseURL, p.APIKey, p.Proxy)
	cfg.RatePerSecond, cfg.RatePerMinute = p.RatePerSecond, p.RatePerMinute
	cfg.ReasoningEffort = p.ReasoningEffort
	return &cfg
}

// POST /api/report/generate?task=&format=docx|md&locale=&template_id=&finding_ids=
func (s *Server) generateReport(w http.ResponseWriter, r *http.Request) {
	t := s.m.ResolveTask(r.URL.Query().Get("task"))
	if t == nil {
		writeErr(w, 404, "no such task")
		return
	}
	s.reportMu.Lock()
	if j := s.reportJobs[t.ID]; j != nil && j.Status == "generating" {
		snap := *j // copy under lock; the goroutine mutates *j concurrently
		s.reportMu.Unlock()
		writeJSON(w, 200, snap)
		return
	}
	job := &reportJob{Status: "generating", StartedAt: time.Now()}
	s.reportJobs[t.ID] = job
	snap := *job
	s.reportMu.Unlock()

	in := s.buildReportInput(t, r.URL.Query())
	in.SetAppRevision(BuildVersion)
	taskID := t.ID
	taskDesc := t.Description
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format"))) // ""/docx | md
	go func() {
		startedAt := time.Now()
		mode := reportLearningMode()
		failureRecorded := false
		recordFailure := func(stage, code string, renderingError bool) {
			if failureRecorded {
				return
			}
			failureRecorded = true
			s.recordReportingGenerationFailure(s.ctx, t, taskID, format,
				reportingMetricLocale(in), mode, stage, code, renderingError, startedAt)
		}
		// A panic in the builder must not leave the job stuck in "generating" forever.
		defer func() {
			if rec := recover(); rec != nil {
				s.reportMu.Lock()
				job.Status = "failed"
				job.Error = fmt.Sprintf("report generation panic: %v", rec)
				s.reportMu.Unlock()
				recordFailure("panic", "panic", true)
			}
		}()
		var outPath string
		var err error
		var recordReportingUsage func()
		var guidanceOutcome string
		gateBlocked := false
		// skillInputs says whether this format consumed the resolved reporting
		// files. SARIF is built from findings alone, so recording template
		// digests for it would claim inputs it never read.
		skillInputs := deliverableConsumesSkillInputs(format)
		// Deliverable exit gate (Redcat): refuse to emit a report while any confirmed
		// finding of this task is unproven or a provisional verdict remains.
		gate := func() error {
			tid, perr := strconv.ParseInt(taskID, 10, 64)
			if perr != nil {
				return nil // a non-numeric task id is handled by the builder; not a gate concern
			}
			rows, gerr := s.m.pg.ReportableFindings(tid)
			if gerr != nil {
				return fmt.Errorf("report blocked: cannot verify finding completeness: %w", gerr)
			}
			rf := make([]verify.ReportableFinding, 0, len(rows))
			for _, r := range rows {
				rf = append(rf, verify.ReportableFinding{ID: r.ID, Severity: r.Severity, Status: r.Status, HasReproduce: r.HasReproduce, Provisional: r.Provisional})
			}
			if gerr := verify.CheckReportable(rf); gerr != nil {
				gateBlocked = true
				return gerr
			}
			return nil
		}
		if skillInputs {
			// Freeze this generation's reporting inputs before any rendering
			// starts: a mid-job edit applies to the next job, and the snapshot
			// identifies exactly the content that was rendered from.
			report.ResolveGenInput(in)
			// Phase 7: consume owner-approved presentation-only guidance, if the
			// mode allows it and every check passes. Called after the freeze and
			// before rendering; a failure leaves baseline content in place, and the
			// returned func appends the one usage event once the artifact exists.
			recordReportingUsage = s.applyReportingGenerationGuidanceTracked(s.ctx, t, in, format, &guidanceOutcome)
		}
		if format == "md" || format == "markdown" {
			outPath, err = report.GenerateMarkdownFile(s.ctx, s.m.pg, in, filepath.Join(s.m.dir, "reports"), taskID, gate)
		} else if format == "sarif" {
			// SARIF deliverable: same exit gate as DOCX/MD, then a SARIF 2.1.0 document
			// from the already-assembled findings. A blocked gate sets the job failed.
			if ger := gate(); ger != nil {
				s.reportMu.Lock()
				job.Status = "failed"
				job.Error = ger.Error()
				s.reportMu.Unlock()
				recordFailure("gate", "gate_blocked", false)
				return
			}
			sv := make([]report.SARIFFinding, 0, len(in.Findings))
			for _, f := range in.Findings {
				sv = append(sv, report.SARIFFinding{
					ID:        f.FindingID,
					VulnClass: f.VulnClass,
					Severity:  f.Severity,
					Summary:   f.Summary,
					Target:    f.Target,
				})
			}
			outPath = filepath.Join(s.m.dir, "reports", fmt.Sprintf("task-%s-%d.sarif", report.SafeName(taskID), time.Now().Unix()))
			err = report.WriteSARIF(outPath, report.BuildSARIF(sv, report.SARIFOptions{ToolVersion: "blackdragon"}))
		} else {
			outPath, err = report.GenerateDocx(s.ctx, s.m.pg, in, filepath.Join(s.m.dir, "reports"), taskID, gate)
		}
		s.reportMu.Lock()
		if err != nil {
			job.Status = "failed"
			job.Error = err.Error()
			s.reportMu.Unlock()
			stage, code, renderingError := "rendering", "render_failed", true
			if gateBlocked {
				stage, code, renderingError = "gate", "gate_blocked", false
			}
			recordFailure(stage, code, renderingError)
			return
		}
		job.Status = "done"
		job.path = outPath
		job.Filename = filepath.Base(outPath)
		s.reportMu.Unlock()
		// persist to the reports list (report management page)
		var size int64
		if fi, e := os.Stat(outPath); e == nil {
			size = fi.Size()
		}
		repID, addErr := s.m.pg.AddReport(taskID, taskDesc, filepath.Base(outPath), outPath, size, in.CompanyName)
		// Record WHICH inputs produced this report. Runs after the artifact and
		// the report row; a failure here is logged and never fails the job.
		var rep *db.Report
		var reportID *int64
		if addErr == nil {
			rep = &db.Report{ID: repID}
			id := repID
			reportID = &id
		} else {
			s.noteReportingAccountingError("report_row")
			log.Printf("[report] task %s generated but not added to the report list: %v", taskID, addErr)
		}
		snapshotIntegrity := db.ReportingSnapshotIntegrityUnavailable
		if skillInputs {
			var snapErr error
			snapshotIntegrity, snapErr = saveReportSnapshotWithIntegrity(s.m.pg, rep, taskID, in.Bundle)
			if snapErr != nil {
				s.noteReportingAccountingError("snapshot")
				log.Printf("[report] snapshot not recorded: %v", snapErr)
			}
		}
		// Accounting describes a produced deliverable, so the one usage event is
		// appended only after the artifact (and its report row) exists. It is
		// best-effort: a failure is logged by the recorder and never fails the job.
		failureRecorded = true
		if recordReportingUsage != nil {
			recordReportingUsage()
		}
		// Phase 10: hash the final artifact and append the immutable generation
		// manifest plus delivered metric event. Also best-effort; failures bump
		// the independent accounting error counter instead of the job.
		s.finishReportingGeneration(s.ctx, reportingGenerationSuccess{
			Task: t, TaskID: taskID, Format: format, Mode: mode,
			UsageOutcome: guidanceOutcome, Input: in, OutputPath: outPath,
			ReportID: reportID, PersistenceFailed: addErr != nil,
			SnapshotIntegrity: snapshotIntegrity, StartedAt: startedAt,
		})
	}()
	writeJSON(w, 202, snap)
}

// GET /api/report/status?task= — poll async generation state.
func (s *Server) reportStatus(w http.ResponseWriter, r *http.Request) {
	t := s.m.ResolveTask(r.URL.Query().Get("task"))
	if t == nil {
		writeErr(w, 404, "no such task")
		return
	}
	s.reportMu.Lock()
	job := s.reportJobs[t.ID]
	if job == nil {
		s.reportMu.Unlock()
		writeJSON(w, 200, map[string]any{"status": "idle"})
		return
	}
	snap := *job // copy under lock; the goroutine may be mutating *job
	s.reportMu.Unlock()
	writeJSON(w, 200, snap)
}

// GET /api/report/download?task= — stream the finished report.
func (s *Server) downloadReport(w http.ResponseWriter, r *http.Request) {
	t := s.m.ResolveTask(r.URL.Query().Get("task"))
	if t == nil {
		writeErr(w, 404, "no such task")
		return
	}
	s.reportMu.Lock()
	job := s.reportJobs[t.ID]
	var status, path, filename string
	if job != nil {
		status, path, filename = job.Status, job.path, job.Filename
	}
	s.reportMu.Unlock()
	if job == nil || status != "done" || path == "" {
		writeErr(w, 404, "report not generated yet")
		return
	}
	w.Header().Set("Content-Type", reportContentType(path))
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	http.ServeFile(w, r, path)
}

// reportContentType gives the download MIME by extension (.docx / .md / .zip).
func reportContentType(path string) string {
	switch {
	case strings.HasSuffix(strings.ToLower(path), ".zip"):
		return "application/zip"
	case strings.HasSuffix(strings.ToLower(path), ".md"):
		return "text/markdown; charset=utf-8"
	default:
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	}
}

// reportableStatuses is the triage-state set a report includes by default:
// findings a human (or the retester) has triaged as real. pending/in_progress
// are untriaged work-in-progress; false_positive/ignored/duplicate are
// explicitly excluded.
var reportableStatuses = map[string]bool{
	db.FindingConfirmed:    true,
	db.FindingResolved:     true,
	db.FindingFixed:        true,
	db.FindingRiskAccepted: true,
}

// buildReportInput flattens the task's triaged findings + org-level report
// settings into the report input, with optional query overrides for the cover
// metadata and finding subset.
func (s *Server) buildReportInput(t *Task, q map[string][]string) *report.GenInput {
	// One profile resolution serves both the narrative and the snapshot's
	// model-configuration id, so the recorded id is the one actually used.
	llm, llmProfileID := s.reportLLMConfigWithID()
	in := s.buildReportParts(t, q, llm)
	if llmProfileID > 0 {
		in.SetModelConfigID(fmt.Sprintf("llm-profile-%d", llmProfileID))
	}
	return in
}

// buildReportParts flattens the task's findings and report settings with the
// already-resolved report-role LLM config.
func (s *Server) buildReportParts(t *Task, q map[string][]string, llm *agent.Config) *report.GenInput {
	get := func(k string) string {
		if v := q[k]; len(v) > 0 {
			return strings.TrimSpace(v[0])
		}
		return ""
	}
	// Optional named template: preset cover/org metadata + default language.
	var tmpl *db.ReportTemplate
	if tid, _ := strconv.ParseInt(get("template_id"), 10, 64); tid > 0 {
		tmpl, _ = s.m.pg.GetReportTemplate(tid)
	}
	locale := get("locale") // "" | zh-CN | zh-TW | en-US
	if locale == "" && tmpl != nil {
		locale = tmpl.Locale
	}
	// Only reuse the persisted (Chinese) enrichment for zh-CN reports; for zh-TW/
	// en-US we regenerate per-finding so the whole report is in the target language.
	reuseEnrichment := locale == "" || strings.EqualFold(locale, "zh-CN")
	// Optional subset: ?finding_ids=12,15,18 selects specific findings.
	idFilter := parseInt64Set(get("finding_ids"))
	all := get("all") == "1" // include untriaged findings too

	fs, _, err := s.m.pg.ListFindingsPage(db.FindingFilter{TaskID: t.ID, Sort: "severity"}, 1, 1000)
	if err != nil {
		fs = nil
	}
	findings := make([]report.FindingInput, 0, len(fs))
	for _, f := range fs {
		if idFilter != nil && !idFilter[f.ID] {
			continue
		}
		if idFilter == nil && !all && !reportableStatuses[f.Status] {
			continue
		}
		// Detail fetch: reproduction (verbatim in-situ record) and the full
		// report markdown live only on the row, not in list queries.
		fi := report.FindingInput{
			FindingID:    f.ID, // RedDragon keys evidence/enrichment on the finding id
			VulnClass:    f.VulnClass,
			Severity:     f.Severity,
			Summary:      f.Summary,
			PoC:          f.Evidence,
			CreatedAt:    f.CreatedAt,
			Reproduction: f.Reproduction,
		}
		if full, err := s.m.pg.GetFinding(f.ID); err == nil && full != nil {
			fi.Reproduction = full.Reproduction
			// Ground the AI prose in the finding's OWN recorded content (evidence
			// markdown + detailed report) — real recorded material, never invented.
			fi.Transcript = strings.TrimSpace(strings.Join([]string{full.Report, full.Evidence}, "\n\n"))
			if len([]rune(fi.Transcript)) > 40000 {
				fi.Transcript = string([]rune(fi.Transcript)[:40000])
			}
		}
		// Reuse persisted enrichment (from the findings page "AI analysis") so the
		// report is consistent with what the user reviewed and skips a redundant
		// LLM call.
		if enr, _ := s.m.pg.GetFindingEnrichment(f.ID); enr != nil {
			if reuseEnrichment {
				fi.Enrichment = reportEnrichmentFromDB(enr)
			}
			if strings.TrimSpace(enr.Severity) != "" {
				fi.Severity = enr.Severity // honor human severity override (language-agnostic)
			}
		}
		findings = append(findings, fi)
	}
	counts := map[string]int{}
	if a := s.m.Assets(); a != nil {
		if taskID, convErr := strconv.ParseInt(t.ID, 10, 64); convErr == nil {
			if c, err := a.CountsByTypeForTask(taskID); err == nil {
				counts = c
			}
		} else if c, err := a.CountsByType(); err == nil {
			counts = c
		}
	}
	// Cover project name uses the SHORT task name, never the whole description —
	// a target list pasted into the description would otherwise blow up the cover.
	// The full description feeds the AI narrative via Scope instead.
	project := defaultStrSrv(t.Name, "Penetration Testing Project")
	if len([]rune(project)) > 40 {
		project = "Penetration Testing Project"
	}

	// Resolve org-level cover metadata. Precedence: explicit query param >
	// selected template > singleton report settings > built-in default.
	rs, _ := s.m.pg.GetReportSettings()
	var personnel []report.PersonInput
	companyName, companyEn, cvss, logoRel := "", "", "3.1", ""
	if rs != nil {
		_ = json.Unmarshal(rs.Personnel, &personnel)
		companyName, companyEn = rs.CompanyName, rs.CompanyNameEn
		cvss = defaultStrSrv(rs.CVSSVersion, "3.1")
		logoRel = rs.LogoPath
	}
	if tmpl != nil {
		if strings.TrimSpace(tmpl.CompanyName) != "" {
			companyName = tmpl.CompanyName
		}
		if strings.TrimSpace(tmpl.CompanyNameEn) != "" {
			companyEn = tmpl.CompanyNameEn
		}
		cvss = defaultStrSrv(tmpl.CVSSVersion, cvss)
		if strings.TrimSpace(tmpl.LogoPath) != "" {
			logoRel = tmpl.LogoPath
		}
		var tp []report.PersonInput
		if json.Unmarshal(tmpl.Personnel, &tp) == nil && len(tp) > 0 {
			personnel = tp
		}
	}
	logoPath := ""
	if strings.TrimSpace(logoRel) != "" {
		logoPath = filepath.Join(s.m.dir, logoRel) // stored relative → absolute for python
	}
	return &report.GenInput{
		CompanyName:   defaultStrSrv(get("company"), companyName),
		CompanyNameEn: companyEn,
		ClientName:    get("client"),
		ProjectName:   defaultStrSrv(get("project"), project),
		Scope:         strings.TrimSpace(t.Description), // full scope → AI narrative context, not the cover
		ReportTitle:   get("title"),                     // empty → BuildDoc applies a locale-aware default
		Version:       defaultStrSrv(get("version"), "V1.0"),
		Locale:        defaultStrSrv(locale, "zh-CN"),
		CVSSVersion:   cvss,
		LogoPath:      logoPath,
		Personnel:     personnel,
		Findings:      findings,
		AssetCounts:   counts,
		SkillDir:      s.skillDir,
		DataDir:       s.m.dir, // redacts internal scratch paths from client deliverables
		LLM:           llm,
	}
}

func defaultStrSrv(v, d string) string {
	if strings.TrimSpace(v) == "" {
		return d
	}
	return v
}

// parseInt64Set parses "12,15,18" into a set. Returns nil when empty so callers
// treat "no filter" as "all findings".
func parseInt64Set(csv string) map[int64]bool {
	csv = strings.TrimSpace(csv)
	if csv == "" {
		return nil
	}
	set := map[int64]bool{}
	for _, p := range strings.Split(csv, ",") {
		if id, err := strconv.ParseInt(strings.TrimSpace(p), 10, 64); err == nil {
			set[id] = true
		}
	}
	if len(set) == 0 {
		return nil
	}
	return set
}
