// Reporting-learning domain shapes (Phases 6-10 HTTP payloads). These mirror the
// owner-only JSON APIs in server/reporting_*.go; everything here is declarative
// review data, never operational guidance.

export interface ReportingProposalChange {
  target: string;
  section?: string;
  locale?: string;
  before?: string;
  after: string;
}

export interface ReportingFeedbackRef {
  id: number;
  snapshot_id?: number;
  category?: string;
  summary?: string;
}

export interface ReportingEvaluationRef {
  evaluation_id: number;
  baseline_eval_id?: number;
  content_digest: string;
  rubric_revision: string;
  subject_identity: string;
  reviewer_identity: string;
  calibration: string;
  status: string;
  hard_gates_passed: boolean;
}

export interface ReportingRollbackTargetRef {
  revision_id?: number;
  content_digest: string;
  bundle_digest?: string;
  release_ref?: string;
}

export interface ReportingProposalDraft {
  id?: string;
  company_id?: number;
  kind: string;
  title?: string;
  rationale: string;
  parent_revision_id?: number | null;
  parent_digest?: string;
  changes: ReportingProposalChange[];
  formats: string[];
  locales: string[];
  feedback: ReportingFeedbackRef[];
  reviewed_asset_digests: Record<string, string>;
  evaluation: ReportingEvaluationRef;
  rollback_target: ReportingRollbackTargetRef;
  validation_summary?: string[];
  content_digest?: string;
  proposal_digest?: string;
}

export interface ReportingProposalView {
  id: number;
  company_id: number;
  proposal_id?: string;
  kind: string;
  status: "pending" | "approved" | "rejected" | string;
  content_digest: string;
  proposal_digest: string;
  evaluation_id: number;
  rollback_revision_id: number;
  rollback_content_digest: string;
  created_by: string;
  created_at: string;
  title?: string;
  rationale?: string;
  formats?: string[];
  locales?: string[];
  proposal?: ReportingProposalDraft;
  reviewed_asset_digests?: Record<string, string>;
  evaluation_ref?: ReportingEvaluationRef;
  rollback_target_ref?: ReportingRollbackTargetRef;
}

export interface ReportingCurrentPointer {
  company_id: number;
  proposal_id: number;
  proposal_digest: string;
  updated_by: string;
  updated_at: string;
}

export interface ReportingDecision {
  id: number;
  company_id: number;
  proposal_id: number;
  action: string;
  decided_by: string;
  reason?: string;
  expected_current_id: number;
  expected_current_digest?: string;
  previous_current_id: number;
  resulting_current_id: number;
  proposal_digest: string;
  created_at: string;
}

export interface ReportingAssetRef {
  path: string;
  digest: string;
  size: number;
}

export interface ReportingAssetBundleView {
  id: number;
  kind: "baseline" | "revision" | string;
  manifest_digest: string;
  parent_bundle_id?: number | null;
  proposal_id?: number | null;
  git_revision: string;
  git_review_digest: string;
  evaluation_id?: number;
  evaluation_run_id?: number;
  evaluation_input_id?: string;
  evaluation_content_digest?: string;
  evaluation_evidence_digest?: string;
  rubric_revision?: string;
  rubric_hash?: string;
  corpus_id?: string;
  corpus_digest?: string;
  controls_digest?: string;
  locales: string[];
  formats: string[];
  assets: ReportingAssetRef[];
  created_by: string;
  created_at: string;
}

export interface ReportingEvaluationSide {
  role: string;
  evaluation_id: number;
  status: string;
  calibration: string;
  content_digest: string;
  rubric_revision: string;
  subject_identity: string;
  reviewer_identity: string;
  candidate_asset?: string;
  candidate_revision?: string;
  corpus?: { id: string; digest: string; cases: number };
  gates: ReportingGate[];
  criteria: ReportingCriterion[];
  evidence_present: boolean;
}

export interface ReportingGate {
  id: string;
  state: string;
  detail: string;
}

export interface ReportingCriterion {
  criterion_id: string;
  cases_total: number;
  cases_passed: number;
  cases_failed: number;
  first_run_failures: number;
  failure_detail?: string;
}

export interface ReportingComparisonRow {
  criterion_id: string;
  baseline_passed: number;
  candidate_passed: number;
  cases_total: number;
  rendering_errors: number;
  fallback_count: number;
  persistence_failures: number;
  evaluation_input_id?: string;
  baseline_output_digest?: string;
  candidate_output_digest?: string;
}

export interface ReportingEvaluationRunView {
  id: number;
  run_id: number;
  company_id: number;
  idempotency_key: string;
  status: string;
  calibration: string;
  reason_code: string;
  draft_digest: string;
  content_digest: string;
  evaluation_input_id: string;
  baseline_output_digest: string;
  candidate_output_digest: string;
  rubric_revision: string;
  rubric_hash: string;
  corpus: { id: string; digest: string; cases: number };
  reviewer_identity: string;
  subject_identity: string;
  controls: Record<string, unknown>;
  improvement_target: string;
  acceptable_variation: string;
  created_by: string;
  created_at: string;
  updated_at: string;
  completed_at?: string | null;
  evaluation_id: number;
  baseline_evaluation_id?: number | null;
  candidate_evaluation_id?: number | null;
  baseline?: ReportingEvaluationSide | null;
  candidate?: ReportingEvaluationSide | null;
  comparison: ReportingComparisonRow[];
}

export interface ReportingProposalDetail {
  proposal: ReportingProposalView;
  diff?: string;
  diff_stats?: { files_changed: number; additions: number; deletions: number };
  changes?: {
    target: string;
    operation: string;
    additions: number;
    deletions: number;
    unified: string;
  }[];
  verification_error?: string;
  verification_state?: "verified" | "failed" | "unavailable" | string;
  verified?: boolean;
  evaluation?: {
    id: number;
    company_id?: number;
    content_digest?: string;
    rubric_revision?: string;
    subject_identity?: string;
    reviewer_identity?: string;
    calibration?: string;
    status?: string;
  };
  criteria?: ReportingCriterion[];
  evidence?: {
    schema_version?: number;
    rubric_revision?: string;
    rubric_hash?: string;
    candidate_asset?: string;
    candidate_revision?: string;
    corpus?: { id: string; digest: string; cases: number };
    controls?: ReportingGate[];
    criteria?: {
      criterion_id: string;
      cases_total: number;
      cases_passed: number;
      cases_failed: number;
    }[];
  };
  eligibility?: { eligible: boolean; reasons: string[] };
  history: ReportingDecision[];
  current?: ReportingCurrentPointer | null;
  rollback_target?:
    | ReportingProposalView
    | {
        revision_id: number;
        release_ref?: string;
        content_digest: string;
      }
    | null;
  asset_bundle?: ReportingAssetBundleView;
  asset_bundle_error?: string;
  baseline_bundle?: ReportingAssetBundleView;
  baseline_bundle_error?: string;
  paired_results?: ReportingComparisonRow[];
  paired_results_error?: string;
  evaluation_run?: {
    id: number;
    status: string;
    calibration: string;
    reason_code: string;
    rubric_revision: string;
    rubric_hash: string;
    corpus_id: string;
    corpus_digest: string;
    corpus_cases: number;
    reviewer_identity: string;
    subject_identity: string;
    evaluation_input_id: string;
    baseline_output_digest: string;
    candidate_output_digest: string;
    improvement_target: string;
    acceptable_variation: string;
    controls?: Record<string, unknown>;
    created_by: string;
    created_at: string;
    completed_at?: string | null;
  };
  feedback_lineage: ReportingFeedbackRef[];
  gate_reasons: { source: string; id?: string; state: string; detail?: string }[];
  evaluation_error?: string;
  evidence_error?: string;
}

export interface ReportingEvaluationRequest {
  idempotency_key: string;
  draft: ReportingProposalDraft;
  subject_identity?: string;
  improvement_target: string;
  acceptable_variation: string;
  controls: {
    fixture_id: string;
    subject_config: string;
    resource_budget: string;
    seed?: number;
    renderer: string;
  };
}

export interface ReportingUsageStats {
  company_id: number;
  total: number;
  applied: number;
  fallback: number;
  observed: number;
  shadow: number;
  approved_attempts: number;
  applied_rate: number | null;
  fallback_rate: number | null;
  last_event_at?: string;
}

export interface ReportingEvaluationStats {
  company_id: number;
  total: number;
  scored: number;
  blocked: number;
  failed: number;
  unavailable: number;
  calibration_passed: number;
  calibration_failed: number;
  calibration_unknown: number;
  last_evaluation_at?: string;
}

export interface ReportingBacklog {
  company_id: number;
  pending_proposals: number;
  oldest_pending_at?: string;
  pending_older_than_24h: number;
  approved_proposals: number;
  rejected_proposals: number;
  current_proposal_id: number;
  current_proposal_digest?: string;
  current_updated_at?: string;
}

export interface ReportingDecisionStats {
  company_id: number;
  approvals: number;
  rejections: number;
  rollbacks: number;
  last_decision_at?: string;
}

export interface ReportingGenerationStats {
  company_id: number;
  total_attempts: number;
  delivered: number;
  failed: number;
  first_run_attempts: number;
  first_run_failures: number;
  retries: number;
  rendering_errors: number;
  fallback_count: number;
  persistence_failures: number;
  snapshot_ok: number;
  snapshot_missing: number;
  snapshot_mismatch: number;
  snapshot_unavailable: number;
  latency_available: number;
  latency_unavailable: number;
  latency_avg_ms: number | null;
  latency_min_ms?: number;
  latency_max_ms?: number;
  latency_p95_ms?: number;
  input_tokens_total: number | null;
  output_tokens_total: number | null;
  cost_micros_total: number | null;
  input_token_samples: number;
  output_token_samples: number;
  cost_samples: number;
  tokens_unavailable: number;
  cost_unavailable: number;
  unavailable_controls: string[];
  manifest_count: number;
}

export interface ReportingGenerationTrend {
  day: string;
  attempts: number;
  delivered: number;
  failed: number;
  first_run_failures: number;
  rendering_errors: number;
  fallback_count: number;
  persistence_failures: number;
  latency_samples: number;
  latency_avg_ms: number | null;
  input_tokens_total: number | null;
  output_tokens_total: number | null;
  cost_micros_total: number | null;
}

export interface ReportingQualityCriterion {
  criterion_id: string;
  evaluations: number;
  cases_total: number;
  cases_passed: number;
  cases_failed: number;
  first_run_failures: number;
  cost_micros: number | null;
  cost_samples: number;
  latency_samples: number;
  latency_avg_ms: number | null;
}

export interface ReportingQualityComparison {
  criterion_id: string;
  comparisons: number;
  cases_total: number;
  baseline_passed: number;
  candidate_passed: number;
  rendering_errors: number;
  fallback_count: number;
  persistence_failures: number;
}

export interface ReportingQualityTrend {
  day: string;
  evaluations: number;
  scored: number;
  blocked: number;
  failed: number;
  unavailable: number;
  cases_total: number;
  cases_passed: number;
  cases_failed: number;
  first_run_failures: number;
  cost_micros: number | null;
  latency_samples: number;
  latency_avg_ms: number | null;
}

export interface ReportingQualityStats {
  company_id: number;
  criteria: ReportingQualityCriterion[];
  comparisons: ReportingQualityComparison[];
  trends: ReportingQualityTrend[];
}

export interface ReportingRevisionHistoryEntry {
  id: number;
  action: string;
  proposal_id?: number;
  decided_by: string;
  reason?: string;
  previous_current_id: number;
  resulting_current_id: number;
  proposal_digest?: string;
  expected_current_id?: number;
  expected_current_digest?: string;
  baseline_bundle_id?: number;
  baseline_bundle_digest?: string;
  created_at: string;
}

export interface ReportingMetricsResponse {
  company_id: number;
  learning: {
    mode: string;
    default_mode: string;
    setting: string;
    note: string;
  };
  window: { since: string; until: string };
  usage: ReportingUsageStats;
  evaluations: ReportingEvaluationStats;
  backlog: ReportingBacklog;
  decisions: ReportingDecisionStats;
  recent_decisions: ReportingDecision[];
  generations: ReportingGenerationStats;
  generation_trends: ReportingGenerationTrend[];
  quality: ReportingQualityStats;
  reliability: {
    delivered_rate: number | null;
    render_failure_rate: number | null;
    persistence_failure_rate: number | null;
    first_run_failure_rate: number | null;
    fallback_rate: number | null;
    evaluation_blocked_rate: number | null;
    accounting_errors: number;
  };
  denominators: Record<string, number>;
  revision_history: ReportingRevisionHistoryEntry[];
  restore_state: {
    company_id: number;
    bundle_id: number;
    target_proposal_id: number;
    updated_by: string;
    updated_at: string;
  } | null;
  monitoring: { accounting_errors: number; requests_are_read_only: boolean };
}

export interface ReportingMaintenanceReport {
  company_id: number;
  limit: number;
  read_only: boolean;
  generated_at: string;
  items: {
    source: string;
    id: number;
    proposal_id: number;
    proposal_digest?: string;
    kind?: string;
    task_id?: string;
    status: string;
    reason?: string;
    created_at: string;
  }[];
  truncated: boolean;
  suggestions: string[];
}

export interface ReportingDecisionRequest {
  expected_current_id: number;
  expected_current_digest?: string;
  reason: string;
}

export interface ReportingDecisionResponse {
  decision: Record<string, unknown>;
  current: ReportingCurrentPointer | null;
}

export interface ReportingDraftContext {
  company_id: number;
  locale: string;
  current: ReportingCurrentPointer | null;
  parent_revision: {
    revision_id: number;
    content_digest: string;
    proposal_digest: string;
  } | null;
  rollback_target: {
    revision_id: number;
    content_digest: string;
    release_ref?: string;
  };
  assets: { path: string; digest: string; size: number; content: string }[];
  feedback: {
    id: number;
    snapshot_id: number;
    category: string;
    verdict: string;
    created_at: string;
  }[];
}
