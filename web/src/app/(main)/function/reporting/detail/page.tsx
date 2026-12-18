"use client";

import * as React from "react";

import Link from "next/link";
import { useSearchParams } from "next/navigation";

import { ArrowLeftIcon } from "lucide-react";

import {
  ReportingAccessDenied,
  ReportingErrorAlert,
  ReportingNotice,
  ReportingStatusBadge,
} from "@/components/reporting-ui";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { t } from "@/i18n";
import { ApiError, api } from "@/lib/api";
import { formatReportingDate, reportingErrorMessage } from "@/lib/reporting-format";
import type { ReportingDecisionRequest, ReportingProposalDetail, ReportingProposalView } from "@/lib/reporting-types";
import { useActiveCompanyID } from "@/stores/company/company-store";

export default function ReportingProposalDetailPage() {
  return (
    <React.Suspense fallback={null}>
      <ReportingProposalDetailInner />
    </React.Suspense>
  );
}

function ReportingProposalDetailInner() {
  const companyId = useActiveCompanyID();
  const params = useSearchParams();
  const id = Number(params.get("id") || 0);

  if (companyId === null) {
    return (
      <div className="p-4">
        <Card>
          <CardHeader>
            <CardTitle>{t("Select a company")}</CardTitle>
            <CardDescription>
              {t("Reporting review is company-scoped. Choose a company in the sidebar to open a proposal.")}
            </CardDescription>
          </CardHeader>
        </Card>
      </div>
    );
  }
  return <ReportingDetailWorkspace key={`${companyId}:${id}`} companyId={companyId} proposalId={id} />;
}

function ReportingDetailWorkspace({ companyId, proposalId }: { companyId: number; proposalId: number }) {
  const [detail, setDetail] = React.useState<ReportingProposalDetail | null>(null);
  const [loading, setLoading] = React.useState(true);
  const [denied, setDenied] = React.useState(false);
  const [notFound, setNotFound] = React.useState(false);
  const [error, setError] = React.useState("");
  const [reason, setReason] = React.useState("");
  const [decisionBusy, setDecisionBusy] = React.useState("");
  const [decisionError, setDecisionError] = React.useState("");
  const [decisionSuccess, setDecisionSuccess] = React.useState("");
  const [stale, setStale] = React.useState(false);
  const requestSeq = React.useRef(0);

  const load = React.useCallback(async () => {
    if (!Number.isInteger(proposalId) || proposalId <= 0) {
      setLoading(false);
      setNotFound(true);
      setDetail(null);
      return;
    }
    const seq = ++requestSeq.current;
    setLoading(true);
    setError("");
    try {
      const res = await api.reportingProposal(companyId, proposalId);
      if (seq !== requestSeq.current) return;
      setDetail(res);
      setDenied(false);
      setNotFound(false);
      setStale(false);
    } catch (err) {
      if (seq !== requestSeq.current) return;
      if (err instanceof ApiError && (err.status === 403 || err.status === 401)) {
        if (err.status === 403) {
          setDenied(true);
          setDetail(null);
        } else {
          setError(t("A verified named-user session is required."));
        }
      } else if (err instanceof ApiError && err.status === 404) {
        setNotFound(true);
        setDetail(null);
      } else {
        setError(reportingErrorMessage(err));
      }
    } finally {
      if (seq === requestSeq.current) setLoading(false);
    }
  }, [companyId, proposalId]);

  React.useEffect(() => {
    void load();
  }, [load]);

  async function submitDecision(action: "approve" | "reject" | "rollback" | "rollback_baseline") {
    if (!detail) return;
    if (!reason.trim()) {
      setDecisionError(t("A reason is required for an owner decision."));
      return;
    }
    if (stale) {
      setDecisionError(t("Reload and review the latest state before deciding again."));
      return;
    }
    const current = detail.current;
    const body: ReportingDecisionRequest = {
      expected_current_id: current ? current.proposal_id : 0,
      expected_current_digest: current ? current.proposal_digest : "",
      reason: reason.trim(),
    };
    setDecisionBusy(action);
    setDecisionError("");
    setDecisionSuccess("");
    try {
      if (action === "rollback_baseline") {
        await api.reportingRollbackBaseline(companyId, body);
      } else {
        await api.reportingDecide(companyId, proposalId, action, body);
      }
      setDecisionSuccess(t("Owner decision recorded. Reloading the latest proposal state."));
      setReason("");
      await load();
    } catch (err) {
      if (err instanceof ApiError && err.status === 409) {
        setStale(true);
        setReason("");
        setDecisionError(
          t("The proposal or current pointer changed. Reload and review the latest state before deciding again."),
        );
      } else if (err instanceof ApiError && err.status === 403) {
        setDenied(true);
        setDetail(null);
      } else {
        setDecisionError(reportingErrorMessage(err));
      }
    } finally {
      setDecisionBusy("");
    }
  }

  if (denied) {
    return (
      <div className="flex flex-col gap-4 p-4">
        <BackLink />
        <ReportingAccessDenied />
      </div>
    );
  }

  if (loading && !detail) {
    return (
      <div className="flex flex-col gap-4 p-4">
        <BackLink />
        <p className="text-sm text-muted-foreground">{t("Loading…")}</p>
      </div>
    );
  }

  if (notFound) {
    return (
      <div className="flex flex-col gap-4 p-4">
        <BackLink />
        <Card>
          <CardHeader>
            <CardTitle>{t("No proposal selected")}</CardTitle>
            <CardDescription>{t("Choose a proposal from the review queue to open its details.")}</CardDescription>
          </CardHeader>
        </Card>
      </div>
    );
  }

  if (error || !detail) {
    return (
      <div className="flex flex-col gap-4 p-4">
        <BackLink />
        {error ? <ReportingErrorAlert message={error} onRetry={() => void load()} /> : null}
      </div>
    );
  }

  const proposal = detail.proposal;
  const changes = proposal.proposal?.changes ?? [];
  const current = detail.current;
  const expectedPointer = current ? `#${current.proposal_id}` : t("Baseline");
  const canApproveReject = proposal.status === "pending";
  const canRollback = proposal.status === "approved" && !!current && current.proposal_id !== proposal.id;
  const canRestoreBaseline =
    !!current &&
    current.proposal_id === proposal.id &&
    proposal.status === "approved" &&
    proposal.rollback_revision_id === 0;
  const hasAnyAction = canApproveReject || canRollback || canRestoreBaseline;
  const rollbackTargetView = renderRollbackTarget(detail.rollback_target);

  return (
    <div className="flex flex-col gap-4 p-4">
      <BackLink />
      <Card>
        <CardHeader className="flex flex-col gap-2 sm:flex-row sm:items-start sm:justify-between">
          <div>
            <CardTitle>
              {t("Proposal #{id}", { id: proposal.id })} ·{" "}
              {proposal.title || proposal.proposal?.title || t("Untitled proposal")}
            </CardTitle>
            <CardDescription>
              {t("Review the declarative change, evidence, Git binding and exact rollback target before deciding.")}
            </CardDescription>
          </div>
          <div className="flex flex-wrap gap-2">
            <ReportingStatusBadge status={proposal.status} />
            {detail.verification_state ? <ReportingStatusBadge status={detail.verification_state} /> : null}
            {detail.evaluation?.status ? <ReportingStatusBadge status={detail.evaluation.status} /> : null}
          </div>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          <p className="text-sm">{proposal.rationale || proposal.proposal?.rationale || "—"}</p>
          <dl className="grid gap-3 text-sm sm:grid-cols-2 lg:grid-cols-3">
            <MetaItem label={t("Kind")} value={proposal.kind} />
            <MetaItem
              label={t("Formats")}
              value={(proposal.formats ?? proposal.proposal?.formats ?? []).join(", ") || "—"}
            />
            <MetaItem
              label={t("Locales")}
              value={(proposal.locales ?? proposal.proposal?.locales ?? []).join(", ") || "—"}
            />
            <MetaItem label={t("Created by")} value={proposal.created_by} />
            <MetaItem label={t("Created")} value={formatReportingDate(proposal.created_at)} />
            <MetaItem label={t("Evaluation")} value={proposal.evaluation_id ? `#${proposal.evaluation_id}` : "—"} />
            <MetaItem
              label={t("Current revision")}
              value={
                current
                  ? `#${current.proposal_id} · ${current.proposal_digest.slice(0, 16)}… · ${current.updated_by} · ${formatReportingDate(current.updated_at)}`
                  : t("Baseline")
              }
            />
            <MetaItem label={t("Exact rollback target")} value={rollbackTargetView} />
            <MetaItem label={t("Proposal digest")} value={proposal.proposal_digest} mono />
            <MetaItem label={t("Content digest")} value={proposal.content_digest} mono />
          </dl>
          {detail.rollback_target &&
          "revision_id" in detail.rollback_target &&
          detail.rollback_target.revision_id > 0 ? (
            <Link
              prefetch={false}
              className="text-sm underline underline-offset-2"
              href={`/function/reporting/detail?id=${(detail.rollback_target as { revision_id: number }).revision_id}`}
            >
              {t("Open rollback target revision")}
            </Link>
          ) : null}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>{t("Asset bundle and Git review")}</CardTitle>
          <CardDescription>
            {t("Immutable retained assets bound to the trusted release revision and review digest.")}
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          {detail.asset_bundle_error ? <ReportingErrorAlert message={detail.asset_bundle_error} /> : null}
          {detail.asset_bundle ? (
            <BundleView bundle={detail.asset_bundle} />
          ) : (
            <p className="text-sm text-muted-foreground">
              {t("No retained asset bundle is attached to this proposal yet.")}
            </p>
          )}
          {detail.baseline_bundle ? (
            <div>
              <h3 className="mb-2 text-sm font-medium">{t("Baseline bundle")}</h3>
              <BundleView bundle={detail.baseline_bundle} />
            </div>
          ) : null}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>{t("Before and after")}</CardTitle>
          <CardDescription>{t("Declarative text changes included in this proposal.")}</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          {changes.length === 0 ? (
            <p className="text-sm text-muted-foreground">{t("No declarative changes were recorded.")}</p>
          ) : (
            changes.map((change, index) => (
              <div key={`${change.target}-${index}`} className="rounded-lg border p-3">
                <div className="flex flex-wrap items-center gap-2 text-sm">
                  <code className="font-mono text-xs">{change.target}</code>
                  {change.section ? (
                    <span>
                      {t("Section")}: {change.section}
                    </span>
                  ) : null}
                  {change.locale ? (
                    <span>
                      {t("Locale")}: {change.locale}
                    </span>
                  ) : null}
                </div>
                <div className="mt-3 grid gap-3 md:grid-cols-2">
                  <div>
                    <p className="mb-1 text-xs font-medium text-muted-foreground">{t("Before")}</p>
                    <pre className="max-h-72 overflow-auto whitespace-pre-wrap break-words rounded-md bg-muted/50 p-2 font-mono text-xs">
                      {change.before || ""}
                    </pre>
                  </div>
                  <div>
                    <p className="mb-1 text-xs font-medium text-muted-foreground">{t("After")}</p>
                    <pre className="max-h-72 overflow-auto whitespace-pre-wrap break-words rounded-md bg-muted/50 p-2 font-mono text-xs">
                      {change.after || ""}
                    </pre>
                  </div>
                </div>
              </div>
            ))
          )}
          {detail.diff ? (
            <div>
              <h3 className="mb-2 text-sm font-medium">{t("Unified diff")}</h3>
              <pre className="max-h-96 overflow-auto whitespace-pre-wrap rounded-md bg-muted/50 p-2 font-mono text-xs">
                {detail.diff}
              </pre>
            </div>
          ) : null}
        </CardContent>
      </Card>

      <div className="grid gap-4 lg:grid-cols-2">
        <Card>
          <CardHeader>
            <CardTitle>{t("Feedback lineage")}</CardTitle>
            <CardDescription>{t("Supporting feedback linked to this proposal.")}</CardDescription>
          </CardHeader>
          <CardContent>
            {detail.feedback_lineage.length === 0 ? (
              <p className="text-sm text-muted-foreground">{t("No linked feedback.")}</p>
            ) : (
              <ul className="flex flex-col gap-2 text-sm">
                {detail.feedback_lineage.map((f) => (
                  <li key={f.id} className="rounded-lg border p-2">
                    <span className="font-mono text-xs">#{f.id}</span>
                    {f.snapshot_id ? ` · ${t("snapshot")} #${f.snapshot_id}` : ""}
                    {f.category ? ` · ${f.category}` : ""}
                    {f.summary ? ` · ${f.summary}` : ""}
                  </li>
                ))}
              </ul>
            )}
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle>{t("Gate reasons and eligibility")}</CardTitle>
            <CardDescription>{t("Independent checks that block or allow owner review.")}</CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-3">
            {detail.verification_error ? <ReportingErrorAlert message={detail.verification_error} /> : null}
            {detail.eligibility ? (
              <p className="text-sm">
                {t("Eligibility")}:{" "}
                <ReportingStatusBadge status={detail.eligibility.eligible ? "eligible" : "unavailable"} />
              </p>
            ) : null}
            {detail.gate_reasons.length === 0 ? (
              <p className="text-sm text-muted-foreground">{t("No blocking gate reasons were reported.")}</p>
            ) : (
              <ul className="flex flex-col gap-2 text-sm">
                {detail.gate_reasons.map((g, idx) => (
                  <li key={`${g.source}-${g.id ?? idx}-${idx}`} className="flex flex-col gap-1 rounded-lg border p-2">
                    <div className="flex flex-wrap items-center gap-2">
                      <ReportingStatusBadge status={g.state} />
                      <span className="font-mono text-xs">{g.id || g.source}</span>
                    </div>
                    {g.detail ? <span className="text-muted-foreground">{g.detail}</span> : null}
                  </li>
                ))}
              </ul>
            )}
            {detail.evidence?.controls?.length ? (
              <div>
                <h3 className="mb-1 text-sm font-medium">{t("Evidence gates")}</h3>
                <ul className="flex flex-col gap-1 text-sm">
                  {detail.evidence.controls.map((control) => (
                    <li key={control.id} className="flex flex-wrap items-center gap-2">
                      <ReportingStatusBadge status={control.state} />
                      <span className="font-mono text-xs">{control.id}</span>
                      {control.detail ? <span className="text-muted-foreground">{control.detail}</span> : null}
                    </li>
                  ))}
                </ul>
              </div>
            ) : null}
          </CardContent>
        </Card>
      </div>

      <Card>
        <CardHeader>
          <CardTitle>{t("Paired evaluation results")}</CardTitle>
          <CardDescription>{t("Baseline and candidate evaluation evidence bound to this proposal.")}</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          {detail.evaluation ? (
            <div className="flex flex-wrap items-center gap-2 text-sm">
              <span>
                {t("Evaluation")} #{detail.evaluation.id}
              </span>
              <ReportingStatusBadge status={detail.evaluation.status} />
              <ReportingStatusBadge status={detail.evaluation.calibration} />
              <span className="text-muted-foreground">{detail.evaluation.rubric_revision}</span>
            </div>
          ) : null}
          {detail.evaluation_run ? (
            <dl className="grid gap-2 text-sm sm:grid-cols-2">
              <MetaItem label={t("Improvement target")} value={detail.evaluation_run.improvement_target} />
              <MetaItem label={t("Acceptable variation")} value={detail.evaluation_run.acceptable_variation} />
              <MetaItem label={t("Evaluation input id")} value={detail.evaluation_run.evaluation_input_id} mono />
              <MetaItem
                label={t("Reviewer")}
                value={`${detail.evaluation_run.reviewer_identity} / ${detail.evaluation_run.subject_identity}`}
              />
            </dl>
          ) : null}
          {detail.paired_results_error ? <ReportingErrorAlert message={detail.paired_results_error} /> : null}
          {(detail.paired_results ?? []).length === 0 ? (
            <p className="text-sm text-muted-foreground">
              {t("No paired baseline/candidate results are recorded for this proposal.")}
            </p>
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
                  {(detail.paired_results ?? []).map((row) => (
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
          <p className="text-xs text-muted-foreground">
            {t(
              "Rates and paired results reflect the persisted evaluation evidence; unavailable values are shown as unavailable, never zero.",
            )}
          </p>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>{t("Owner decision")}</CardTitle>
          <CardDescription>
            {t(
              "An explicit reason and the exact expected current pointer are required. Stale decisions never overwrite a newer revision.",
            )}
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          {stale ? (
            <ReportingNotice tone="warning">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span>{t("State changed. Reload and review the current revision before deciding again.")}</span>
                <Button type="button" size="sm" variant="outline" onClick={() => void load()} disabled={loading}>
                  {t("Reload and review again")}
                </Button>
              </div>
            </ReportingNotice>
          ) : null}
          <dl className="grid gap-2 text-sm sm:grid-cols-2">
            <MetaItem label={t("Expected current pointer")} value={expectedPointer} />
            <MetaItem
              label={t("Expected current digest")}
              value={current ? current.proposal_digest : t("Baseline")}
              mono
            />
          </dl>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="reporting-decision-reason">{t("Decision reason")}</Label>
            <Textarea
              id="reporting-decision-reason"
              value={reason}
              onChange={(e) => setReason(e.target.value)}
              rows={3}
              disabled={stale || decisionBusy !== ""}
              placeholder={t("Explain why this decision is appropriate.")}
              aria-required="true"
            />
          </div>
          {decisionError ? <ReportingErrorAlert message={decisionError} /> : null}
          {decisionSuccess ? <ReportingNotice tone="success">{decisionSuccess}</ReportingNotice> : null}
          {hasAnyAction ? (
            <div className="flex flex-wrap gap-2">
              {canApproveReject ? (
                <>
                  <Button
                    type="button"
                    onClick={() => void submitDecision("approve")}
                    disabled={stale || decisionBusy !== ""}
                  >
                    {decisionBusy === "approve" ? t("Approving…") : t("Approve")}
                  </Button>
                  <Button
                    type="button"
                    variant="outline"
                    onClick={() => void submitDecision("reject")}
                    disabled={stale || decisionBusy !== ""}
                  >
                    {decisionBusy === "reject" ? t("Rejecting…") : t("Reject")}
                  </Button>
                </>
              ) : null}
              {canRollback ? (
                <Button
                  type="button"
                  variant="outline"
                  onClick={() => void submitDecision("rollback")}
                  disabled={stale || decisionBusy !== ""}
                >
                  {decisionBusy === "rollback" ? t("Rolling back…") : t("Rollback to this revision")}
                </Button>
              ) : null}
              {canRestoreBaseline ? (
                <Button
                  type="button"
                  variant="outline"
                  onClick={() => void submitDecision("rollback_baseline")}
                  disabled={stale || decisionBusy !== ""}
                >
                  {decisionBusy === "rollback_baseline" ? t("Restoring…") : t("Restore baseline")}
                </Button>
              ) : null}
            </div>
          ) : (
            <p className="text-sm text-muted-foreground">
              {t("No decision actions are available for this proposal state.")}
            </p>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>{t("Decision history")}</CardTitle>
          <CardDescription>{t("Append-only owner decision record for this proposal.")}</CardDescription>
        </CardHeader>
        <CardContent>
          {detail.history.length === 0 ? (
            <p className="text-sm text-muted-foreground">{t("No decisions have been recorded for this proposal.")}</p>
          ) : (
            <div className="overflow-x-auto">
              <table className="w-full text-sm">
                <thead>
                  <tr className="border-b text-left text-muted-foreground">
                    <th className="py-2 pr-3">{t("When")}</th>
                    <th className="py-2 pr-3">{t("Action")}</th>
                    <th className="py-2 pr-3">{t("Actor")}</th>
                    <th className="py-2 pr-3">{t("Pointer transition")}</th>
                    <th className="py-2 pr-3">{t("Expected")}</th>
                    <th className="py-2">{t("Reason")}</th>
                  </tr>
                </thead>
                <tbody>
                  {detail.history.map((d) => (
                    <tr key={d.id} className="border-b last:border-0">
                      <td className="py-2 pr-3 whitespace-nowrap">{formatReportingDate(d.created_at)}</td>
                      <td className="py-2 pr-3">
                        <ReportingStatusBadge status={d.action} />
                      </td>
                      <td className="py-2 pr-3">{d.decided_by}</td>
                      <td className="py-2 pr-3 font-mono text-xs">
                        {d.previous_current_id || 0} → {d.resulting_current_id || 0}
                      </td>
                      <td className="py-2 pr-3 font-mono text-xs">{d.expected_current_id || 0}</td>
                      <td className="py-2">{d.reason || "—"}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </CardContent>
      </Card>
    </div>
  );
}

function BackLink() {
  return (
    <Link
      href="/function/reporting"
      prefetch={false}
      className="inline-flex items-center gap-1 text-sm text-muted-foreground underline-offset-2 hover:underline"
    >
      <ArrowLeftIcon className="size-4" />
      {t("Back to reporting learning")}
    </Link>
  );
}

function MetaItem({ label, value, mono }: { label: string; value: string; mono?: boolean }) {
  return (
    <div>
      <dt className="text-xs text-muted-foreground">{label}</dt>
      <dd className={mono ? "break-all font-mono text-xs" : "break-words"}>{value || "—"}</dd>
    </div>
  );
}

function BundleView({ bundle }: { bundle: NonNullable<ReportingProposalDetail["asset_bundle"]> }) {
  return (
    <dl className="grid gap-2 text-sm sm:grid-cols-2 lg:grid-cols-3">
      <MetaItem label={t("Bundle")} value={`#${bundle.id} · ${bundle.kind}`} />
      <MetaItem label={t("Git revision")} value={bundle.git_revision} mono />
      <MetaItem label={t("Git review digest")} value={bundle.git_review_digest} mono />
      <MetaItem label={t("Manifest digest")} value={bundle.manifest_digest} mono />
      {bundle.evaluation_input_id ? (
        <MetaItem label={t("Evaluation input id")} value={bundle.evaluation_input_id} mono />
      ) : null}
      {bundle.evaluation_evidence_digest ? (
        <MetaItem label={t("Evaluation evidence digest")} value={bundle.evaluation_evidence_digest} mono />
      ) : null}
      {bundle.rubric_revision ? <MetaItem label={t("Rubric revision")} value={bundle.rubric_revision} /> : null}
      <MetaItem label={t("Locales")} value={bundle.locales.join(", ")} />
      <MetaItem label={t("Formats")} value={bundle.formats.join(", ")} />
      <div className="sm:col-span-2 lg:col-span-3">
        <dt className="text-xs text-muted-foreground">{t("Retained assets")}</dt>
        <dd>
          <ul className="mt-1 flex flex-col gap-1">
            {bundle.assets.map((asset) => (
              <li key={asset.path} className="font-mono text-xs break-all">
                {asset.path} · {asset.digest} · {asset.size} B
              </li>
            ))}
          </ul>
        </dd>
      </div>
    </dl>
  );
}

function renderRollbackTarget(
  target:
    | ReportingProposalView
    | { revision_id: number; release_ref?: string; content_digest: string }
    | null
    | undefined,
): string {
  if (!target) return "—";
  if ("revision_id" in target) {
    if (target.revision_id > 0) {
      return `${t("Revision #{id}", { id: target.revision_id })} · ${target.content_digest}`;
    }
    return `${t("Baseline")} · ${target.release_ref?.trim() ? target.release_ref : "baseline"} · ${target.content_digest}`;
  }
  return `#${target.id} · ${target.status} · ${target.content_digest}`;
}
