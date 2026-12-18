"use client";

import * as React from "react";

import {
  ReportingAccessDenied,
  ReportingErrorAlert,
  ReportingNotice,
  ReportingStatusBadge,
} from "@/components/reporting-ui";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { t } from "@/i18n";
import { ApiError, api } from "@/lib/api";
import {
  formatCostMicros,
  formatLatencyMs,
  formatPercent,
  formatReportingDate,
  formatReportingDay,
  formatWholeNumber,
  reportingErrorMessage,
} from "@/lib/reporting-format";
import type { ReportingMaintenanceReport, ReportingMetricsResponse } from "@/lib/reporting-types";

const WINDOWS = [
  { value: "24h", label: "Last 24 hours" },
  { value: "168h", label: "Last 7 days" },
  { value: "720h", label: "Last 30 days" },
  { value: "2160h", label: "Last 90 days" },
];

function unavailableOr(value: string, fallback: string): string {
  return value || fallback;
}

function denominatorLabel(key: string): string {
  switch (key) {
    case "generation_attempts":
      return t("Generation attempts");
    case "generation_first_runs":
      return t("First-run attempts");
    case "generation_retries":
      return t("Retry attempts");
    case "manifests":
      return t("Generation manifests");
    case "approved_usage_attempts":
      return t("Approved usage attempts");
    case "evaluations":
      return t("Evaluations");
    case "latency_samples":
      return t("Latency samples");
    case "input_token_samples":
      return t("Input token samples");
    case "output_token_samples":
      return t("Output token samples");
    case "cost_samples":
      return t("Cost samples");
    case "evaluated_criterion_cases":
      return t("Evaluated criterion cases");
    default:
      return key;
  }
}

export function ReportingOverview({ companyId }: { companyId: number }) {
  const [windowValue, setWindowValue] = React.useState("720h");
  const [data, setData] = React.useState<ReportingMetricsResponse | null>(null);
  const [loading, setLoading] = React.useState(true);
  const [denied, setDenied] = React.useState(false);
  const [error, setError] = React.useState("");
  const requestSeq = React.useRef(0);
  const [maintenance, setMaintenance] = React.useState<ReportingMaintenanceReport | null>(null);
  const [maintenanceLoading, setMaintenanceLoading] = React.useState(false);
  const [maintenanceError, setMaintenanceError] = React.useState("");

  const load = React.useCallback(async () => {
    const seq = ++requestSeq.current;
    setLoading(true);
    setError("");
    try {
      const res = await api.reportingMetrics(companyId, windowValue);
      if (seq !== requestSeq.current) return;
      setData(res);
      setDenied(false);
    } catch (err) {
      if (seq !== requestSeq.current) return;
      if (err instanceof ApiError && err.status === 403) {
        setDenied(true);
        setData(null);
      } else {
        setData(null);
        setError(reportingErrorMessage(err));
      }
    } finally {
      if (seq === requestSeq.current) setLoading(false);
    }
  }, [companyId, windowValue]);

  React.useEffect(() => {
    void load();
  }, [load]);

  async function runMaintenance() {
    setMaintenanceLoading(true);
    setMaintenanceError("");
    try {
      const report = await api.reportingMaintenance(companyId, 25);
      setMaintenance(report);
    } catch (err) {
      setMaintenanceError(reportingErrorMessage(err));
      setMaintenance(null);
    } finally {
      setMaintenanceLoading(false);
    }
  }

  if (denied) return <ReportingAccessDenied />;

  const g = data?.generations;
  const unavailable = t("Unavailable");

  return (
    <div className="flex flex-col gap-4">
      <Card>
        <CardHeader className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
          <div>
            <CardTitle>{t("Reporting reliability overview")}</CardTitle>
            <CardDescription>
              {t("Company-scoped generation accounting, quality trends, backlog and revision history.")}
            </CardDescription>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <label htmlFor="reporting-window" className="text-xs text-muted-foreground">
              {t("Window")}
            </label>
            <select
              id="reporting-window"
              className="h-8 rounded-lg border border-input bg-background px-2 text-sm"
              value={windowValue}
              onChange={(e) => setWindowValue(e.target.value)}
              disabled={loading}
            >
              {WINDOWS.map((w) => (
                <option key={w.value} value={w.value}>
                  {t(w.label)}
                </option>
              ))}
            </select>
            <Button type="button" variant="outline" size="sm" onClick={() => void load()} disabled={loading}>
              {t("Refresh")}
            </Button>
          </div>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          {loading && !data ? <p className="text-sm text-muted-foreground">{t("Loading…")}</p> : null}
          {error ? <ReportingErrorAlert message={error} onRetry={() => void load()} /> : null}
          {data ? (
            <>
              <div className="flex flex-wrap items-center gap-2 text-sm">
                <span className="text-muted-foreground">{t("Learning mode")}</span>
                <ReportingStatusBadge status={data.learning.mode} />
                <span className="text-muted-foreground">
                  {t("Default mode")}: {data.learning.default_mode}
                </span>
              </div>
              {data.learning.mode === "off" ? (
                <ReportingNotice tone="warning">
                  {t(
                    "Learning is off. No new generation metrics or usage are recorded; existing history remains visible.",
                  )}
                </ReportingNotice>
              ) : null}
              {data.restore_state ? (
                <ReportingNotice>
                  {t("Explicit restore active")}: {t("bundle")} #{data.restore_state.bundle_id}
                  {data.restore_state.target_proposal_id > 0
                    ? ` · ${t("target revision")} #${data.restore_state.target_proposal_id}`
                    : ` · ${t("target baseline")}`}{" "}
                  · {data.restore_state.updated_by} · {formatReportingDate(data.restore_state.updated_at)}
                </ReportingNotice>
              ) : null}
            </>
          ) : null}
        </CardContent>
      </Card>

      {data && g ? (
        <>
          <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
            <MetricCard
              title={t("Delivered artifacts")}
              value={formatWholeNumber(g.delivered) || "0"}
              hint={t("{delivered} of {total} attempts", {
                delivered: g.delivered,
                total: g.total_attempts,
              })}
            />
            <MetricCard
              title={t("Failed builds")}
              value={formatWholeNumber(g.failed) || "0"}
              hint={t("Rendering errors: {count}", { count: g.rendering_errors })}
            />
            <MetricCard
              title={t("First-run failures")}
              value={formatWholeNumber(g.first_run_failures) || "0"}
              hint={t("{failed} of {total} first attempts", {
                failed: g.first_run_failures,
                total: g.first_run_attempts,
              })}
            />
            <MetricCard
              title={t("Fallback rate")}
              value={unavailableOr(formatPercent(data.usage.fallback_rate), unavailable)}
              hint={t("{count} approved attempts", { count: data.usage.approved_attempts })}
            />
            <MetricCard
              title={t("Retries")}
              value={formatWholeNumber(g.retries) || "0"}
              hint={t("Successful retries preserve the first failure.")}
            />
            <MetricCard
              title={t("Persistence failures")}
              value={formatWholeNumber(g.persistence_failures) || "0"}
              hint={t("Report, snapshot or manifest persistence")}
            />
            <MetricCard
              title={t("Snapshot integrity")}
              value={
                g.snapshot_ok + g.snapshot_mismatch + g.snapshot_missing > 0
                  ? t("{ok} ok, {bad} failed", {
                      ok: g.snapshot_ok,
                      bad: g.snapshot_mismatch + g.snapshot_missing,
                    })
                  : unavailable
              }
              hint={t("{count} unavailable", { count: g.snapshot_unavailable })}
            />
            <MetricCard
              title={t("Accounting errors")}
              value={formatWholeNumber(data.monitoring.accounting_errors) || "0"}
              hint={t("Independent counter for failed accounting writes")}
              tone={data.monitoring.accounting_errors > 0 ? "failed" : "neutral"}
            />
          </div>

          <Card>
            <CardHeader>
              <CardTitle>{t("Reliability and denominators")}</CardTitle>
              <CardDescription>
                {t("Rates are unavailable when their denominator is empty; zero is never used for no data.")}
              </CardDescription>
            </CardHeader>
            <CardContent className="grid gap-6 lg:grid-cols-2">
              <div className="overflow-x-auto">
                <table className="w-full text-sm">
                  <thead>
                    <tr className="border-b text-left text-muted-foreground">
                      <th className="py-2 pr-3">{t("Measure")}</th>
                      <th className="py-2 text-right">{t("Value")}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {(
                      [
                        [t("Delivered rate"), data.reliability.delivered_rate],
                        [t("Render failure rate"), data.reliability.render_failure_rate],
                        [t("Persistence failure rate"), data.reliability.persistence_failure_rate],
                        [t("First-run failure rate"), data.reliability.first_run_failure_rate],
                        [t("Fallback rate"), data.reliability.fallback_rate],
                        [t("Evaluation blocked rate"), data.reliability.evaluation_blocked_rate],
                      ] as [string, number | null][]
                    ).map(([label, value]) => (
                      <tr key={label} className="border-b last:border-0">
                        <td className="py-2 pr-3">{label}</td>
                        <td className="py-2 text-right tabular-nums">
                          {unavailableOr(formatPercent(value), unavailable)}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
              <div className="overflow-x-auto">
                <table className="w-full text-sm">
                  <thead>
                    <tr className="border-b text-left text-muted-foreground">
                      <th className="py-2 pr-3">{t("Denominator")}</th>
                      <th className="py-2 text-right">{t("Count")}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {Object.entries(data.denominators).map(([key, value]) => (
                      <tr key={key} className="border-b last:border-0">
                        <td className="py-2 pr-3">{denominatorLabel(key)}</td>
                        <td className="py-2 text-right tabular-nums">{formatWholeNumber(value)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <CardTitle>{t("Generation measurements")}</CardTitle>
              <CardDescription>
                {t("Latency, tokens, cost and unavailable controls for the selected window.")}
              </CardDescription>
            </CardHeader>
            <CardContent className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
              <MeasurementRow
                label={t("Latency average")}
                value={unavailableOr(formatLatencyMs(g.latency_avg_ms), unavailable)}
                hint={t("{count} samples, {missing} unavailable", {
                  count: g.latency_available,
                  missing: g.latency_unavailable,
                })}
              />
              <MeasurementRow
                label={t("Latency range")}
                value={
                  g.latency_min_ms != null && g.latency_max_ms != null
                    ? `${formatLatencyMs(g.latency_min_ms)} – ${formatLatencyMs(g.latency_max_ms)}`
                    : unavailable
                }
                hint={
                  g.latency_p95_ms != null
                    ? t("p95 {value}", { value: formatLatencyMs(g.latency_p95_ms) })
                    : unavailable
                }
              />
              <MeasurementRow
                label={t("Input tokens")}
                value={g.input_tokens_total != null ? formatWholeNumber(g.input_tokens_total) : unavailable}
                hint={t("{count} measured samples", { count: g.input_token_samples })}
              />
              <MeasurementRow
                label={t("Output tokens")}
                value={g.output_tokens_total != null ? formatWholeNumber(g.output_tokens_total) : unavailable}
                hint={t("{count} measured samples", { count: g.output_token_samples })}
              />
              <MeasurementRow
                label={t("Cost")}
                value={g.cost_micros_total != null ? formatCostMicros(g.cost_micros_total) : unavailable}
                hint={t("{count} measured samples", { count: g.cost_samples })}
              />
              <MeasurementRow
                label={t("Historical manifests")}
                value={formatWholeNumber(g.manifest_count) || "0"}
                hint={t("One record per generation, even when inputs repeat")}
              />
              <div className="sm:col-span-2 lg:col-span-3">
                <p className="text-xs text-muted-foreground">{t("Unavailable controls")}</p>
                {g.unavailable_controls.length ? (
                  <div className="mt-1 flex flex-wrap gap-1">
                    {g.unavailable_controls.map((c) => (
                      <ReportingStatusBadge key={c} status={c} />
                    ))}
                  </div>
                ) : (
                  <p className="mt-1 text-sm">{t("None recorded for this window.")}</p>
                )}
              </div>
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <CardTitle>{t("Quality trends and denominators")}</CardTitle>
              <CardDescription>
                {t("Per-criterion evaluation evidence and paired baseline/candidate results.")}
              </CardDescription>
            </CardHeader>
            <CardContent className="flex flex-col gap-6">
              <section>
                <h3 className="mb-2 text-sm font-medium">{t("Criteria")}</h3>
                {data.quality.criteria.length === 0 ? (
                  <p className="text-sm text-muted-foreground">
                    {t("No evaluation criteria recorded for this window.")}
                  </p>
                ) : (
                  <div className="overflow-x-auto">
                    <table className="w-full text-sm">
                      <thead>
                        <tr className="border-b text-left text-muted-foreground">
                          <th className="py-2 pr-3">{t("Criterion")}</th>
                          <th className="py-2 pr-3 text-right">{t("Cases")}</th>
                          <th className="py-2 pr-3 text-right">{t("Passed")}</th>
                          <th className="py-2 pr-3 text-right">{t("Failed")}</th>
                          <th className="py-2 pr-3 text-right">{t("First-run failures")}</th>
                          <th className="py-2 pr-3 text-right">{t("Cost")}</th>
                          <th className="py-2 text-right">{t("Avg latency")}</th>
                        </tr>
                      </thead>
                      <tbody>
                        {data.quality.criteria.map((c) => (
                          <tr key={c.criterion_id} className="border-b last:border-0">
                            <td className="py-2 pr-3 font-mono text-xs">{c.criterion_id}</td>
                            <td className="py-2 pr-3 text-right tabular-nums">{c.cases_total}</td>
                            <td className="py-2 pr-3 text-right tabular-nums">{c.cases_passed}</td>
                            <td className="py-2 pr-3 text-right tabular-nums">{c.cases_failed}</td>
                            <td className="py-2 pr-3 text-right tabular-nums">{c.first_run_failures}</td>
                            <td className="py-2 pr-3 text-right tabular-nums">
                              {c.cost_micros != null ? formatCostMicros(c.cost_micros) : unavailable}
                            </td>
                            <td className="py-2 text-right tabular-nums">
                              {unavailableOr(formatLatencyMs(c.latency_avg_ms), unavailable)}
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}
              </section>

              <section>
                <h3 className="mb-2 text-sm font-medium">{t("Paired comparisons")}</h3>
                {data.quality.comparisons.length === 0 ? (
                  <p className="text-sm text-muted-foreground">
                    {t("No paired comparisons recorded for this window.")}
                  </p>
                ) : (
                  <div className="overflow-x-auto">
                    <table className="w-full text-sm">
                      <thead>
                        <tr className="border-b text-left text-muted-foreground">
                          <th className="py-2 pr-3">{t("Criterion")}</th>
                          <th className="py-2 pr-3 text-right">{t("Comparisons")}</th>
                          <th className="py-2 pr-3 text-right">{t("Cases")}</th>
                          <th className="py-2 pr-3 text-right">{t("Baseline passed")}</th>
                          <th className="py-2 pr-3 text-right">{t("Candidate passed")}</th>
                          <th className="py-2 pr-3 text-right">{t("Rendering errors")}</th>
                          <th className="py-2 pr-3 text-right">{t("Fallback count")}</th>
                          <th className="py-2 text-right">{t("Persistence failures")}</th>
                        </tr>
                      </thead>
                      <tbody>
                        {data.quality.comparisons.map((c) => (
                          <tr key={c.criterion_id} className="border-b last:border-0">
                            <td className="py-2 pr-3 font-mono text-xs">{c.criterion_id}</td>
                            <td className="py-2 pr-3 text-right tabular-nums">{c.comparisons}</td>
                            <td className="py-2 pr-3 text-right tabular-nums">{c.cases_total}</td>
                            <td className="py-2 pr-3 text-right tabular-nums">{c.baseline_passed}</td>
                            <td className="py-2 pr-3 text-right tabular-nums">{c.candidate_passed}</td>
                            <td className="py-2 pr-3 text-right tabular-nums">{c.rendering_errors}</td>
                            <td className="py-2 pr-3 text-right tabular-nums">{c.fallback_count}</td>
                            <td className="py-2 text-right tabular-nums">{c.persistence_failures}</td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}
              </section>

              <section>
                <h3 className="mb-2 text-sm font-medium">{t("Evaluation trend")}</h3>
                {data.quality.trends.length === 0 ? (
                  <p className="text-sm text-muted-foreground">{t("No evaluation trend data for this window.")}</p>
                ) : (
                  <div className="overflow-x-auto">
                    <table className="w-full text-sm">
                      <thead>
                        <tr className="border-b text-left text-muted-foreground">
                          <th className="py-2 pr-3">{t("Day")}</th>
                          <th className="py-2 pr-3 text-right">{t("Evaluations")}</th>
                          <th className="py-2 pr-3 text-right">{t("Scored")}</th>
                          <th className="py-2 pr-3 text-right">{t("Blocked")}</th>
                          <th className="py-2 pr-3 text-right">{t("Failed")}</th>
                          <th className="py-2 pr-3 text-right">{t("Unavailable")}</th>
                          <th className="py-2 pr-3 text-right">{t("Cases")}</th>
                          <th className="py-2 pr-3 text-right">{t("Passed")}</th>
                          <th className="py-2 pr-3 text-right">{t("First-run failures")}</th>
                          <th className="py-2 pr-3 text-right">{t("Cost")}</th>
                          <th className="py-2 text-right">{t("Avg latency")}</th>
                        </tr>
                      </thead>
                      <tbody>
                        {data.quality.trends.map((row) => (
                          <tr key={row.day} className="border-b last:border-0">
                            <td className="py-2 pr-3 whitespace-nowrap">{formatReportingDay(row.day)}</td>
                            <td className="py-2 pr-3 text-right tabular-nums">{row.evaluations}</td>
                            <td className="py-2 pr-3 text-right tabular-nums">{row.scored}</td>
                            <td className="py-2 pr-3 text-right tabular-nums">{row.blocked}</td>
                            <td className="py-2 pr-3 text-right tabular-nums">{row.failed}</td>
                            <td className="py-2 pr-3 text-right tabular-nums">{row.unavailable}</td>
                            <td className="py-2 pr-3 text-right tabular-nums">{row.cases_total}</td>
                            <td className="py-2 pr-3 text-right tabular-nums">{row.cases_passed}</td>
                            <td className="py-2 pr-3 text-right tabular-nums">{row.first_run_failures}</td>
                            <td className="py-2 pr-3 text-right tabular-nums">
                              {row.cost_micros != null ? formatCostMicros(row.cost_micros) : unavailable}
                            </td>
                            <td className="py-2 text-right tabular-nums">
                              {unavailableOr(formatLatencyMs(row.latency_avg_ms), unavailable)}
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}
              </section>

              <section>
                <h3 className="mb-2 text-sm font-medium">{t("Generation trend")}</h3>
                {data.generation_trends.length === 0 ? (
                  <p className="text-sm text-muted-foreground">{t("No generation trend data for this window.")}</p>
                ) : (
                  <div className="overflow-x-auto">
                    <table className="w-full text-sm">
                      <thead>
                        <tr className="border-b text-left text-muted-foreground">
                          <th className="py-2 pr-3">{t("Day")}</th>
                          <th className="py-2 pr-3 text-right">{t("Attempts")}</th>
                          <th className="py-2 pr-3 text-right">{t("Delivered")}</th>
                          <th className="py-2 pr-3 text-right">{t("Failed")}</th>
                          <th className="py-2 pr-3 text-right">{t("First-run failures")}</th>
                          <th className="py-2 pr-3 text-right">{t("Rendering errors")}</th>
                          <th className="py-2 pr-3 text-right">{t("Fallback count")}</th>
                          <th className="py-2 pr-3 text-right">{t("Persistence failures")}</th>
                          <th className="py-2 text-right">{t("Avg latency")}</th>
                        </tr>
                      </thead>
                      <tbody>
                        {data.generation_trends.map((row) => (
                          <tr key={row.day} className="border-b last:border-0">
                            <td className="py-2 pr-3 whitespace-nowrap">{formatReportingDay(row.day)}</td>
                            <td className="py-2 pr-3 text-right tabular-nums">{row.attempts}</td>
                            <td className="py-2 pr-3 text-right tabular-nums">{row.delivered}</td>
                            <td className="py-2 pr-3 text-right tabular-nums">{row.failed}</td>
                            <td className="py-2 pr-3 text-right tabular-nums">{row.first_run_failures}</td>
                            <td className="py-2 pr-3 text-right tabular-nums">{row.rendering_errors}</td>
                            <td className="py-2 pr-3 text-right tabular-nums">{row.fallback_count}</td>
                            <td className="py-2 pr-3 text-right tabular-nums">{row.persistence_failures}</td>
                            <td className="py-2 text-right tabular-nums">
                              {unavailableOr(formatLatencyMs(row.latency_avg_ms), unavailable)}
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}
              </section>
            </CardContent>
          </Card>

          <Card>
            <CardHeader className="flex flex-row items-center justify-between gap-2">
              <div>
                <CardTitle>{t("Backlog and revision history")}</CardTitle>
                <CardDescription>
                  {t("Pending review queue, current revision and the newest owner decisions.")}
                </CardDescription>
              </div>
              <Button type="button" variant="outline" size="sm" onClick={() => void load()} disabled={loading}>
                {t("Refresh")}
              </Button>
            </CardHeader>
            <CardContent className="flex flex-col gap-4">
              <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
                <MetricCard
                  title={t("Pending proposals")}
                  value={formatWholeNumber(data.backlog.pending_proposals) || "0"}
                  hint={t("{count} older than 24h", { count: data.backlog.pending_older_than_24h })}
                />
                <MetricCard
                  title={t("Approved proposals")}
                  value={formatWholeNumber(data.backlog.approved_proposals) || "0"}
                  hint={t("Rejected: {count}", { count: data.backlog.rejected_proposals })}
                />
                <MetricCard
                  title={t("Current revision")}
                  value={data.backlog.current_proposal_id > 0 ? `#${data.backlog.current_proposal_id}` : t("Baseline")}
                  hint={
                    data.backlog.current_proposal_digest
                      ? data.backlog.current_proposal_digest.slice(0, 12)
                      : t("No approved revision")
                  }
                />
                <MetricCard
                  title={t("Oldest pending")}
                  value={unavailableOr(formatReportingDate(data.backlog.oldest_pending_at), t("None"))}
                  hint={t("Decisions in window: {count}", {
                    count: data.decisions.approvals + data.decisions.rejections + data.decisions.rollbacks,
                  })}
                />
              </div>

              <section>
                <h3 className="mb-2 text-sm font-medium">{t("Revision history")}</h3>
                {data.revision_history.length === 0 ? (
                  <p className="text-sm text-muted-foreground">
                    {t("No owner decisions recorded for this company yet.")}
                  </p>
                ) : (
                  <div className="overflow-x-auto">
                    <table className="w-full text-sm">
                      <thead>
                        <tr className="border-b text-left text-muted-foreground">
                          <th className="py-2 pr-3">{t("When")}</th>
                          <th className="py-2 pr-3">{t("Action")}</th>
                          <th className="py-2 pr-3">{t("Actor")}</th>
                          <th className="py-2 pr-3">{t("Revision")}</th>
                          <th className="py-2 pr-3">{t("Pointer transition")}</th>
                          <th className="py-2">{t("Reason")}</th>
                        </tr>
                      </thead>
                      <tbody>
                        {data.revision_history.map((entry, idx) => (
                          <tr key={`${entry.action}-${entry.id}-${idx}`} className="border-b last:border-0">
                            <td className="py-2 pr-3 whitespace-nowrap">{formatReportingDate(entry.created_at)}</td>
                            <td className="py-2 pr-3">
                              <ReportingStatusBadge status={entry.action} />
                            </td>
                            <td className="py-2 pr-3">{entry.decided_by}</td>
                            <td className="py-2 pr-3 font-mono text-xs">
                              {entry.proposal_id ? `#${entry.proposal_id}` : "—"}
                            </td>
                            <td className="py-2 pr-3 font-mono text-xs">
                              {entry.previous_current_id || 0} → {entry.resulting_current_id || 0}
                            </td>
                            <td className="py-2">{entry.reason || "—"}</td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}
              </section>
            </CardContent>
          </Card>

          <Card>
            <CardHeader className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
              <div>
                <CardTitle>{t("Maintenance preview")}</CardTitle>
                <CardDescription>
                  {t("Bounded, read-only preview of pending proposals and recent fallback events.")}
                </CardDescription>
              </div>
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => void runMaintenance()}
                disabled={maintenanceLoading}
              >
                {maintenanceLoading ? t("Loading…") : t("Run maintenance preview")}
              </Button>
            </CardHeader>
            <CardContent className="flex flex-col gap-3">
              {maintenanceError ? <ReportingErrorAlert message={maintenanceError} /> : null}
              {maintenance ? (
                <>
                  <ReportingNotice>
                    {t("Read-only preview generated at {time}", {
                      time: formatReportingDate(maintenance.generated_at),
                    })}
                    {maintenance.truncated ? ` · ${t("Truncated")}` : ""}
                  </ReportingNotice>
                  {maintenance.items.length === 0 ? (
                    <p className="text-sm text-muted-foreground">
                      {t("No maintenance backlog was found for this company.")}
                    </p>
                  ) : (
                    <div className="overflow-x-auto">
                      <table className="w-full text-sm">
                        <thead>
                          <tr className="border-b text-left text-muted-foreground">
                            <th className="py-2 pr-3">{t("Source")}</th>
                            <th className="py-2 pr-3">{t("Status")}</th>
                            <th className="py-2 pr-3">{t("Reason")}</th>
                            <th className="py-2">{t("Created")}</th>
                          </tr>
                        </thead>
                        <tbody>
                          {maintenance.items.map((item) => (
                            <tr key={`${item.source}-${item.id}`} className="border-b last:border-0">
                              <td className="py-2 pr-3">{item.source}</td>
                              <td className="py-2 pr-3">
                                <ReportingStatusBadge status={item.status} />
                              </td>
                              <td className="py-2 pr-3">{item.reason || "—"}</td>
                              <td className="py-2 whitespace-nowrap">{formatReportingDate(item.created_at)}</td>
                            </tr>
                          ))}
                        </tbody>
                      </table>
                    </div>
                  )}
                  {maintenance.suggestions.length ? (
                    <ul className="list-disc pl-5 text-sm text-muted-foreground">
                      {maintenance.suggestions.map((s) => (
                        <li key={s}>{s}</li>
                      ))}
                    </ul>
                  ) : null}
                </>
              ) : (
                <p className="text-sm text-muted-foreground">
                  {t("Run the preview to inspect pending work and fallback events without changing state.")}
                </p>
              )}
            </CardContent>
          </Card>
        </>
      ) : null}
    </div>
  );
}

function MetricCard({
  title,
  value,
  hint,
  tone = "neutral",
}: {
  title: string;
  value: string;
  hint?: string;
  tone?: "neutral" | "failed";
}) {
  return (
    <Card size="sm" className={tone === "failed" ? "ring-red-500/40" : undefined}>
      <CardHeader className="gap-1">
        <CardDescription>{title}</CardDescription>
        <div className="text-xl font-semibold tabular-nums">{value}</div>
        {hint ? <p className="text-xs text-muted-foreground">{hint}</p> : null}
      </CardHeader>
    </Card>
  );
}

function MeasurementRow({ label, value, hint }: { label: string; value: string; hint?: string }) {
  return (
    <div className="rounded-lg border p-3">
      <p className="text-xs text-muted-foreground">{label}</p>
      <p className="mt-1 text-base font-medium tabular-nums">{value}</p>
      {hint ? <p className="mt-1 text-xs text-muted-foreground">{hint}</p> : null}
    </div>
  );
}
