"use client";

import * as React from "react";

import Link from "next/link";

import {
  ReportingAccessDenied,
  ReportingErrorAlert,
  ReportingNotice,
  ReportingStatusBadge,
} from "@/components/reporting-ui";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { t } from "@/i18n";
import { ApiError, api } from "@/lib/api";
import { formatReportingDate, reportingErrorMessage } from "@/lib/reporting-format";
import type {
  ReportingDraftContext,
  ReportingEvaluationRequest,
  ReportingEvaluationRunView,
  ReportingProposalDraft,
  ReportingProposalView,
} from "@/lib/reporting-types";

const KINDS = [
  { value: "summary", label: "Summary" },
  { value: "section_organization", label: "Section organization" },
  { value: "localization", label: "Localization" },
  { value: "references", label: "References" },
  { value: "checklist_wording", label: "Checklist wording" },
  { value: "remediation_presentation", label: "Remediation presentation" },
  { value: "formatting", label: "Formatting" },
  { value: "guidance", label: "Guidance" },
];

const FORMATS = [
  { value: "docx", label: "DOCX" },
  { value: "md", label: "Markdown" },
];

type DraftFormState = {
  kind: string;
  title: string;
  rationale: string;
  format: string;
  locale: string;
  target: string;
  section: string;
  before: string;
  after: string;
  feedbackIds: number[];
  extraFeedback: string;
  improvementTarget: string;
  acceptableVariation: string;
  fixtureId: string;
  subjectConfig: string;
  resourceBudget: string;
  seed: string;
  renderer: string;
};

function newIdempotencyKey(): string {
  if (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function") {
    return `draft-${crypto.randomUUID()}`;
  }
  return `draft-${Date.now()}-${Math.random().toString(16).slice(2)}`;
}

function initialForm(): DraftFormState {
  return {
    kind: "formatting",
    title: "",
    rationale: "",
    format: "docx",
    locale: "en-US",
    target: "",
    section: "",
    before: "",
    after: "",
    feedbackIds: [],
    extraFeedback: "",
    improvementTarget: "keep the report concise while preserving every finding",
    acceptableVariation: "no decrease in readability or completeness pass counts",
    fixtureId: "reporting-heldout-v1",
    subjectConfig: "reporting-draft",
    resourceBudget: "deterministic",
    seed: "42",
    renderer: "markdown-text-v1",
  };
}

function parseExtraFeedbackIds(raw: string): number[] {
  return raw
    .split(/[,\s]+/)
    .map((part) => Number(part.trim()))
    .filter((n) => Number.isInteger(n) && n > 0);
}

function buildDraft(form: DraftFormState, companyId: number, context: ReportingDraftContext): ReportingProposalDraft {
  const asset = context.assets.find((a) => a.path === form.target);
  if (!asset) throw new Error("Choose a reviewed reporting asset for the change target.");
  const feedbackIds = Array.from(new Set([...form.feedbackIds, ...parseExtraFeedbackIds(form.extraFeedback)])).sort(
    (a, b) => a - b,
  );
  if (feedbackIds.length === 0) throw new Error("Select or enter at least one supporting feedback id.");
  const rollback = context.rollback_target;
  const parent = context.parent_revision;
  return {
    company_id: companyId,
    kind: form.kind,
    title: form.title.trim(),
    rationale: form.rationale.trim(),
    parent_revision_id: parent ? parent.revision_id : undefined,
    changes: [
      {
        target: asset.path,
        section: form.section.trim() || undefined,
        locale: form.locale.trim(),
        before: form.before,
        after: form.after,
      },
    ],
    formats: [form.format],
    locales: [form.locale.trim()],
    feedback: feedbackIds.map((id) => ({ id })),
    reviewed_asset_digests: { [asset.path]: asset.digest },
    evaluation: {
      evaluation_id: 0,
      content_digest: "",
      rubric_revision: "",
      subject_identity: "",
      reviewer_identity: "",
      calibration: "",
      status: "",
      hard_gates_passed: false,
    },
    rollback_target:
      rollback.revision_id > 0
        ? { revision_id: rollback.revision_id, content_digest: rollback.content_digest }
        : {
            revision_id: 0,
            content_digest: rollback.content_digest,
            release_ref: rollback.release_ref?.trim() ? rollback.release_ref : "baseline",
          },
  };
}

export function ReportingDraftEvaluation({ companyId }: { companyId: number }) {
  const [form, setForm] = React.useState<DraftFormState>(initialForm);
  const [context, setContext] = React.useState<ReportingDraftContext | null>(null);
  const [contextLoading, setContextLoading] = React.useState(true);
  const [contextError, setContextError] = React.useState("");
  const [denied, setDenied] = React.useState(false);
  const instanceId = React.useId();
  const [idempotencyKey, setIdempotencyKey] = React.useState(
    () => `draft-${instanceId.replace(/[^a-zA-Z0-9_-]/g, "")}`,
  );
  const [run, setRun] = React.useState<ReportingEvaluationRunView | null>(null);
  const [evaluating, setEvaluating] = React.useState(false);
  const [actionError, setActionError] = React.useState("");
  const [creating, setCreating] = React.useState(false);
  const [created, setCreated] = React.useState<ReportingProposalView | null>(null);

  const invalidateEvaluation = React.useCallback(() => {
    setRun(null);
    setActionError("");
    setCreated(null);
    setIdempotencyKey(newIdempotencyKey());
  }, []);

  const patchForm = React.useCallback(
    (patch: Partial<DraftFormState>) => {
      setForm((prev) => ({ ...prev, ...patch }));
      invalidateEvaluation();
    },
    [invalidateEvaluation],
  );

  const loadContext = React.useCallback(
    async (locale: string) => {
      setContextLoading(true);
      setContextError("");
      try {
        const ctx = await api.reportingDraftContext(companyId, locale);
        setContext(ctx);
        setDenied(false);
      } catch (err) {
        if (err instanceof ApiError && err.status === 403) {
          setDenied(true);
          setContext(null);
        } else {
          setContextError(reportingErrorMessage(err));
        }
      } finally {
        setContextLoading(false);
      }
    },
    [companyId],
  );

  React.useEffect(() => {
    void loadContext("en-US");
  }, [loadContext]);

  const runId = run?.run_id;
  const runStatus = run?.status;
  React.useEffect(() => {
    if (!runId || runStatus !== "running") return;
    let alive = true;
    const timer = window.setInterval(async () => {
      try {
        const next = await api.reportingEvaluation(companyId, runId);
        if (alive) setRun(next);
      } catch (err) {
        if (alive) setActionError(reportingErrorMessage(err));
      }
    }, 2000);
    return () => {
      alive = false;
      window.clearInterval(timer);
    };
  }, [companyId, runId, runStatus]);

  async function startEvaluation(e: React.FormEvent) {
    e.preventDefault();
    if (!context) {
      setActionError(t("Load the draft context before starting an evaluation."));
      return;
    }
    setActionError("");
    setCreated(null);
    let draft: ReportingProposalDraft;
    try {
      draft = buildDraft(form, companyId, context);
    } catch (err) {
      setActionError(reportingErrorMessage(err));
      return;
    }
    if (!form.after.trim()) {
      setActionError(t("Enter the replacement text after the change."));
      return;
    }
    if (!form.rationale.trim() || !form.improvementTarget.trim() || !form.acceptableVariation.trim()) {
      setActionError(t("Rationale, improvement target and acceptable variation are required."));
      return;
    }
    const seed = Number.parseInt(form.seed, 10);
    const body: ReportingEvaluationRequest = {
      idempotency_key: idempotencyKey,
      draft,
      improvement_target: form.improvementTarget.trim(),
      acceptable_variation: form.acceptableVariation.trim(),
      controls: {
        fixture_id: form.fixtureId.trim(),
        subject_config: form.subjectConfig.trim(),
        resource_budget: form.resourceBudget.trim(),
        seed: Number.isFinite(seed) ? seed : 0,
        renderer: form.renderer.trim(),
      },
    };
    setEvaluating(true);
    try {
      const res = await api.reportingStartEvaluation(companyId, body);
      setRun(res);
    } catch (err) {
      if (err instanceof ApiError && err.status === 403) {
        setDenied(true);
        setContext(null);
      } else {
        setActionError(reportingErrorMessage(err));
      }
    } finally {
      setEvaluating(false);
    }
  }

  async function createProposal() {
    if (!context || !run || run.status !== "scored" || !run.evaluation_id) return;
    setCreating(true);
    setActionError("");
    try {
      const draft = buildDraft(form, companyId, context);
      const proposal = await api.reportingCreateProposal(companyId, {
        ...draft,
        evaluation: {
          evaluation_id: run.evaluation_id,
          baseline_eval_id: run.baseline_evaluation_id ?? undefined,
          content_digest: "",
          rubric_revision: "",
          subject_identity: "",
          reviewer_identity: "",
          calibration: "",
          status: "",
          hard_gates_passed: false,
        },
      });
      setCreated(proposal);
    } catch (err) {
      if (err instanceof ApiError && err.status === 403) {
        setDenied(true);
        setContext(null);
      } else {
        setActionError(reportingErrorMessage(err));
      }
    } finally {
      setCreating(false);
    }
  }

  if (denied) return <ReportingAccessDenied />;

  const selectedAsset = context?.assets.find((a) => a.path === form.target);
  const canCreate = run?.status === "scored" && !!run.evaluation_id && !created;

  return (
    <div className="flex flex-col gap-4">
      <Card>
        <CardHeader className="flex flex-col gap-2 sm:flex-row sm:items-start sm:justify-between">
          <div>
            <CardTitle>{t("Draft and evaluation")}</CardTitle>
            <CardDescription>
              {t(
                "Prepare a declarative change, freeze the evaluation inputs, and create a pending proposal only after a complete scored run.",
              )}
            </CardDescription>
          </div>
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() => void loadContext(form.locale.trim() || "en-US")}
            disabled={contextLoading}
          >
            {contextLoading ? t("Loading…") : t("Reload draft context")}
          </Button>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          {contextError ? (
            <ReportingErrorAlert
              message={contextError}
              onRetry={() => void loadContext(form.locale.trim() || "en-US")}
            />
          ) : null}
          {context ? (
            <div className="grid gap-2 text-sm sm:grid-cols-2">
              <div className="rounded-lg border p-3">
                <p className="text-xs text-muted-foreground">{t("Current revision")}</p>
                <p className="mt-1">
                  {context.current
                    ? `#${context.current.proposal_id} · ${context.current.proposal_digest.slice(0, 16)}…`
                    : t("Baseline")}
                </p>
              </div>
              <div className="rounded-lg border p-3">
                <p className="text-xs text-muted-foreground">{t("Rollback target for the new draft")}</p>
                <p className="mt-1">
                  {context.rollback_target.revision_id > 0
                    ? t("Revision #{id}", { id: context.rollback_target.revision_id })
                    : `${t("Baseline")} · ${context.rollback_target.release_ref || "baseline"}`}
                </p>
                <p className="mt-1 break-all font-mono text-xs text-muted-foreground">
                  {context.rollback_target.content_digest}
                </p>
              </div>
            </div>
          ) : null}
          {context && context.assets.length === 0 && !contextLoading ? (
            <ReportingNotice tone="warning">
              {t(
                "No reviewed reporting assets were found for this locale. Change the locale and reload the draft context.",
              )}
            </ReportingNotice>
          ) : null}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>{t("Draft change")}</CardTitle>
          <CardDescription>
            {t(
              "Only declarative reporting content is allowed. Editing any field invalidates the previous evaluation result.",
            )}
          </CardDescription>
        </CardHeader>
        <CardContent>
          <form className="flex flex-col gap-4" onSubmit={startEvaluation}>
            <div className="grid gap-3 md:grid-cols-2">
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="reporting-kind">{t("Kind")}</Label>
                <select
                  id="reporting-kind"
                  className="h-9 rounded-lg border border-input bg-background px-2 text-sm"
                  value={form.kind}
                  onChange={(e) => patchForm({ kind: e.target.value })}
                >
                  {KINDS.map((k) => (
                    <option key={k.value} value={k.value}>
                      {t(k.label)}
                    </option>
                  ))}
                </select>
              </div>
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="reporting-title">{t("Title")}</Label>
                <Input
                  id="reporting-title"
                  value={form.title}
                  onChange={(e) => patchForm({ title: e.target.value })}
                  placeholder={t("Short review title")}
                />
              </div>
              <div className="flex flex-col gap-1.5 md:col-span-2">
                <Label htmlFor="reporting-rationale">{t("Rationale")}</Label>
                <Textarea
                  id="reporting-rationale"
                  value={form.rationale}
                  onChange={(e) => patchForm({ rationale: e.target.value })}
                  rows={2}
                  required
                />
              </div>
            </div>

            <div className="grid gap-3 md:grid-cols-4">
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="reporting-format">{t("Format")}</Label>
                <select
                  id="reporting-format"
                  className="h-9 rounded-lg border border-input bg-background px-2 text-sm"
                  value={form.format}
                  onChange={(e) => patchForm({ format: e.target.value })}
                >
                  {FORMATS.map((f) => (
                    <option key={f.value} value={f.value}>
                      {f.label}
                    </option>
                  ))}
                </select>
              </div>
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="reporting-locale">{t("Locale")}</Label>
                <Input
                  id="reporting-locale"
                  value={form.locale}
                  onChange={(e) => patchForm({ locale: e.target.value })}
                  placeholder="en-US"
                />
              </div>
              <div className="flex flex-col gap-1.5 md:col-span-2">
                <Label htmlFor="reporting-target">{t("Reviewed asset target")}</Label>
                <select
                  id="reporting-target"
                  className="h-9 rounded-lg border border-input bg-background px-2 text-sm"
                  value={form.target}
                  onChange={(e) => {
                    const asset = context?.assets.find((a) => a.path === e.target.value);
                    patchForm({
                      target: e.target.value,
                      before: asset ? asset.content : form.before,
                    });
                  }}
                >
                  <option value="">{t("Select a reviewed asset")}</option>
                  {(context?.assets ?? []).map((a) => (
                    <option key={a.path} value={a.path}>
                      {a.path}
                    </option>
                  ))}
                </select>
              </div>
            </div>

            <div className="grid gap-3 md:grid-cols-2">
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="reporting-section">{t("Section (optional)")}</Label>
                <Input
                  id="reporting-section"
                  value={form.section}
                  onChange={(e) => patchForm({ section: e.target.value })}
                />
              </div>
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="reporting-reviewed-digest">{t("Reviewed asset digest")}</Label>
                <Input
                  id="reporting-reviewed-digest"
                  value={selectedAsset?.digest ?? ""}
                  readOnly
                  className="font-mono text-xs"
                  placeholder={t("Select an asset to fill the reviewed digest")}
                />
              </div>
            </div>

            <div className="grid gap-3 md:grid-cols-2">
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="reporting-before">{t("Before text")}</Label>
                <Textarea
                  id="reporting-before"
                  value={form.before}
                  onChange={(e) => patchForm({ before: e.target.value })}
                  rows={6}
                  className="font-mono text-xs"
                  required
                />
              </div>
              <div className="flex flex-col gap-1.5">
                <div className="flex items-center justify-between gap-2">
                  <Label htmlFor="reporting-after">{t("After text")}</Label>
                  <Button type="button" size="sm" variant="ghost" onClick={() => patchForm({ after: form.before })}>
                    {t("Copy before to after")}
                  </Button>
                </div>
                <Textarea
                  id="reporting-after"
                  value={form.after}
                  onChange={(e) => patchForm({ after: e.target.value })}
                  rows={6}
                  className="font-mono text-xs"
                  required
                />
              </div>
            </div>

            <fieldset className="rounded-lg border p-3">
              <legend className="px-1 text-sm font-medium">{t("Supporting feedback lineage")}</legend>
              {context && context.feedback.length > 0 ? (
                <div className="flex max-h-40 flex-col gap-1 overflow-y-auto">
                  {context.feedback.map((f) => {
                    const checked = form.feedbackIds.includes(f.id);
                    return (
                      <label key={f.id} className="flex items-center gap-2 text-sm">
                        <input
                          type="checkbox"
                          checked={checked}
                          onChange={(e) => {
                            const next = e.target.checked
                              ? [...form.feedbackIds, f.id]
                              : form.feedbackIds.filter((id) => id !== f.id);
                            patchForm({ feedbackIds: next });
                          }}
                        />
                        <span className="font-mono text-xs">#{f.id}</span>
                        <span>
                          {f.category}: {f.verdict}
                        </span>
                        <span className="text-muted-foreground">
                          snapshot #{f.snapshot_id} · {formatReportingDate(f.created_at)}
                        </span>
                      </label>
                    );
                  })}
                </div>
              ) : (
                <p className="text-sm text-muted-foreground">
                  {t("No company-scoped feedback candidates were found. Enter feedback ids below.")}
                </p>
              )}
              <div className="mt-3 flex flex-col gap-1.5">
                <Label htmlFor="reporting-extra-feedback">{t("Additional feedback ids (comma separated)")}</Label>
                <Input
                  id="reporting-extra-feedback"
                  value={form.extraFeedback}
                  onChange={(e) => patchForm({ extraFeedback: e.target.value })}
                  placeholder="12, 34"
                />
              </div>
            </fieldset>

            <div className="grid gap-3 md:grid-cols-2">
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="reporting-improvement-target">{t("Improvement target")}</Label>
                <Textarea
                  id="reporting-improvement-target"
                  value={form.improvementTarget}
                  onChange={(e) => patchForm({ improvementTarget: e.target.value })}
                  rows={2}
                  required
                />
              </div>
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="reporting-acceptable-variation">{t("Acceptable variation")}</Label>
                <Textarea
                  id="reporting-acceptable-variation"
                  value={form.acceptableVariation}
                  onChange={(e) => patchForm({ acceptableVariation: e.target.value })}
                  rows={2}
                  required
                />
              </div>
            </div>

            <fieldset className="rounded-lg border p-3">
              <legend className="px-1 text-sm font-medium">{t("Evaluation controls")}</legend>
              <div className="grid gap-3 md:grid-cols-5">
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor="reporting-fixture">{t("Fixture id")}</Label>
                  <Input
                    id="reporting-fixture"
                    value={form.fixtureId}
                    onChange={(e) => patchForm({ fixtureId: e.target.value })}
                  />
                </div>
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor="reporting-subject-config">{t("Subject config")}</Label>
                  <Input
                    id="reporting-subject-config"
                    value={form.subjectConfig}
                    onChange={(e) => patchForm({ subjectConfig: e.target.value })}
                  />
                </div>
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor="reporting-resource-budget">{t("Resource budget")}</Label>
                  <Input
                    id="reporting-resource-budget"
                    value={form.resourceBudget}
                    onChange={(e) => patchForm({ resourceBudget: e.target.value })}
                  />
                </div>
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor="reporting-seed">{t("Seed")}</Label>
                  <Input
                    id="reporting-seed"
                    type="number"
                    value={form.seed}
                    onChange={(e) => patchForm({ seed: e.target.value })}
                  />
                </div>
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor="reporting-renderer">{t("Renderer")}</Label>
                  <Input
                    id="reporting-renderer"
                    value={form.renderer}
                    onChange={(e) => patchForm({ renderer: e.target.value })}
                  />
                </div>
              </div>
            </fieldset>

            <div className="flex flex-wrap items-center gap-2">
              <Button type="submit" disabled={evaluating || contextLoading || !context}>
                {evaluating ? t("Evaluating…") : t("Start evaluation")}
              </Button>
              <span className="text-xs text-muted-foreground">
                {t("Idempotency key")}: <code className="break-all">{idempotencyKey}</code>
              </span>
            </div>
            {actionError ? <ReportingErrorAlert message={actionError} /> : null}
            {evaluating ? (
              <ReportingNotice>
                <span aria-live="polite">
                  {t("Evaluation in progress. The independent reviewer is scoring the held-out corpus.")}
                </span>
              </ReportingNotice>
            ) : null}
          </form>
        </CardContent>
      </Card>

      {run ? (
        <Card>
          <CardHeader>
            <CardTitle>{t("Evaluation result")}</CardTitle>
            <CardDescription>
              {t("Run #{id}", { id: run.run_id })} · {t("evaluation #{id}", { id: run.evaluation_id })}
            </CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-4">
            <div className="flex flex-wrap items-center gap-2">
              <ReportingStatusBadge status={run.status} pending={run.status === "running"} />
              <span className="text-sm text-muted-foreground">{t("Calibration")}:</span>
              <ReportingStatusBadge status={run.calibration} />
              {run.reason_code ? (
                <span className="text-sm text-muted-foreground">
                  {t("Reason")}: <code>{run.reason_code}</code>
                </span>
              ) : null}
            </div>
            {run.status !== "scored" ? (
              <ReportingNotice tone="warning">
                {t(
                  "This run is not scored. It cannot create a pending proposal until calibration and hard gates pass with complete evidence.",
                )}
              </ReportingNotice>
            ) : null}
            <div className="grid gap-2 text-xs sm:grid-cols-2">
              <DigestRow label={t("Evaluation input id")} value={run.evaluation_input_id} />
              <DigestRow label={t("Draft digest")} value={run.draft_digest} />
              <DigestRow label={t("Content digest")} value={run.content_digest} />
              <DigestRow label={t("Baseline output digest")} value={run.baseline_output_digest} />
              <DigestRow label={t("Candidate output digest")} value={run.candidate_output_digest} />
              <DigestRow label={t("Rubric revision")} value={run.rubric_revision} />
              <DigestRow label={t("Reviewer")} value={run.reviewer_identity} />
              <DigestRow label={t("Subject")} value={run.subject_identity} />
              <DigestRow
                label={t("Corpus")}
                value={`${run.corpus.id} · ${run.corpus.cases} ${t("cases")} · ${run.corpus.digest}`}
              />
            </div>
            <section>
              <h3 className="mb-2 text-sm font-medium">{t("Paired results")}</h3>
              {run.comparison.length === 0 ? (
                <p className="text-sm text-muted-foreground">{t("No paired results were returned.")}</p>
              ) : (
                <div className="overflow-x-auto">
                  <table className="w-full text-sm">
                    <thead>
                      <tr className="border-b text-left text-muted-foreground">
                        <th className="py-2 pr-3">{t("Criterion")}</th>
                        <th className="py-2 pr-3 text-right">{t("Baseline passed")}</th>
                        <th className="py-2 pr-3 text-right">{t("Candidate passed")}</th>
                        <th className="py-2 pr-3 text-right">{t("Cases")}</th>
                        <th className="py-2 pr-3 text-right">{t("Rendering errors")}</th>
                        <th className="py-2 pr-3 text-right">{t("Fallback count")}</th>
                        <th className="py-2 text-right">{t("Persistence failures")}</th>
                      </tr>
                    </thead>
                    <tbody>
                      {run.comparison.map((row) => (
                        <tr key={row.criterion_id} className="border-b last:border-0">
                          <td className="py-2 pr-3 font-mono text-xs">{row.criterion_id}</td>
                          <td className="py-2 pr-3 text-right tabular-nums">{row.baseline_passed}</td>
                          <td className="py-2 pr-3 text-right tabular-nums">{row.candidate_passed}</td>
                          <td className="py-2 pr-3 text-right tabular-nums">{row.cases_total}</td>
                          <td className="py-2 pr-3 text-right tabular-nums">{row.rendering_errors}</td>
                          <td className="py-2 pr-3 text-right tabular-nums">{row.fallback_count}</td>
                          <td className="py-2 text-right tabular-nums">{row.persistence_failures}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </section>
            {run.candidate || run.baseline ? (
              <section className="grid gap-4 md:grid-cols-2">
                {[run.baseline, run.candidate].filter(Boolean).map((side) => {
                  if (!side) return null;
                  return (
                    <div key={side.role} className="rounded-lg border p-3">
                      <div className="flex items-center gap-2">
                        <h3 className="text-sm font-medium">
                          {t("Side")}: {side.role}
                        </h3>
                        <ReportingStatusBadge status={side.status} />
                        <ReportingStatusBadge status={side.calibration} />
                      </div>
                      <ul className="mt-2 flex flex-col gap-1 text-xs">
                        {side.gates.map((gate) => (
                          <li key={`${side.role}-${gate.id}`} className="flex flex-wrap items-center gap-2">
                            <ReportingStatusBadge status={gate.state} />
                            <span className="font-mono">{gate.id}</span>
                            {gate.detail ? <span className="text-muted-foreground">{gate.detail}</span> : null}
                          </li>
                        ))}
                      </ul>
                    </div>
                  );
                })}
              </section>
            ) : null}
            <div className="flex flex-wrap items-center gap-2">
              <Button type="button" onClick={() => void createProposal()} disabled={!canCreate || creating}>
                {creating ? t("Creating…") : t("Create pending proposal")}
              </Button>
              {created ? (
                <Button type="button" variant="outline" asChild>
                  <Link prefetch={false} href={`/function/reporting/detail?id=${created.id}`}>
                    {t("Open proposal #{id}", { id: created.id })}
                  </Link>
                </Button>
              ) : null}
            </div>
            {created ? (
              <ReportingNotice tone="success">
                {t("Pending proposal #{id} created with digest {digest}.", {
                  id: created.id,
                  digest: created.proposal_digest.slice(0, 16),
                })}
              </ReportingNotice>
            ) : null}
          </CardContent>
        </Card>
      ) : null}
    </div>
  );
}

function DigestRow({ label, value }: { label: string; value: string }) {
  return (
    <div className="rounded-md border p-2">
      <p className="text-muted-foreground">{label}</p>
      <p className="mt-1 break-all font-mono">{value || "—"}</p>
    </div>
  );
}
