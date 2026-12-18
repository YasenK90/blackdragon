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
import { t } from "@/i18n";
import { ApiError, api } from "@/lib/api";
import { formatReportingDate, reportingErrorMessage } from "@/lib/reporting-format";
import type { ReportingCurrentPointer, ReportingProposalView } from "@/lib/reporting-types";

export function ReportingReviewQueue({ companyId }: { companyId: number }) {
  const [proposals, setProposals] = React.useState<ReportingProposalView[]>([]);
  const [current, setCurrent] = React.useState<ReportingCurrentPointer | null>(null);
  const [loading, setLoading] = React.useState(true);
  const [denied, setDenied] = React.useState(false);
  const [error, setError] = React.useState("");
  const requestSeq = React.useRef(0);

  const load = React.useCallback(async () => {
    const seq = ++requestSeq.current;
    setLoading(true);
    setError("");
    try {
      const res = await api.reportingProposals(companyId);
      if (seq !== requestSeq.current) return;
      setProposals(res.proposals ?? []);
      setCurrent(res.current ?? null);
      setDenied(false);
    } catch (err) {
      if (seq !== requestSeq.current) return;
      if (err instanceof ApiError && err.status === 403) {
        setDenied(true);
        setProposals([]);
        setCurrent(null);
      } else {
        setError(reportingErrorMessage(err));
      }
    } finally {
      if (seq === requestSeq.current) setLoading(false);
    }
  }, [companyId]);

  React.useEffect(() => {
    void load();
  }, [load]);

  if (denied) return <ReportingAccessDenied />;

  return (
    <div className="flex flex-col gap-4">
      <Card>
        <CardHeader className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
          <div>
            <CardTitle>{t("Review queue")}</CardTitle>
            <CardDescription>
              {t("Company-scoped reporting proposals and the active revision pointer.")}
            </CardDescription>
          </div>
          <Button type="button" variant="outline" size="sm" onClick={() => void load()} disabled={loading}>
            {t("Refresh")}
          </Button>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          {error ? <ReportingErrorAlert message={error} onRetry={() => void load()} /> : null}
          {loading && proposals.length === 0 ? <p className="text-sm text-muted-foreground">{t("Loading…")}</p> : null}
          <ReportingNotice>
            {current ? (
              <>
                {t("Current revision")}: #{current.proposal_id} ·{" "}
                <code className="break-all">{current.proposal_digest}</code> · {current.updated_by} ·{" "}
                {formatReportingDate(current.updated_at)}
              </>
            ) : (
              <>{t("Current revision: baseline (no approved proposal).")}</>
            )}
          </ReportingNotice>
          {!loading && proposals.length === 0 ? (
            <p className="text-sm text-muted-foreground">
              {t("No reporting proposals for this company yet. Start one from Draft and evaluation.")}
            </p>
          ) : proposals.length > 0 ? (
            <div className="overflow-x-auto">
              <table className="w-full text-sm">
                <thead>
                  <tr className="border-b text-left text-muted-foreground">
                    <th className="py-2 pr-3">{t("Revision")}</th>
                    <th className="py-2 pr-3">{t("Title")}</th>
                    <th className="py-2 pr-3">{t("Kind")}</th>
                    <th className="py-2 pr-3">{t("Status")}</th>
                    <th className="py-2 pr-3">{t("Evaluation")}</th>
                    <th className="py-2 pr-3">{t("Created")}</th>
                    <th className="py-2 pr-3">{t("Rollback target")}</th>
                    <th className="py-2 text-right">{t("Actions")}</th>
                  </tr>
                </thead>
                <tbody>
                  {proposals.map((p) => (
                    <tr key={p.id} className="border-b last:border-0">
                      <td className="py-2 pr-3 font-mono text-xs">
                        #{p.id}
                        {current?.proposal_id === p.id ? (
                          <ReportingStatusBadge status="current" className="ml-2" />
                        ) : null}
                      </td>
                      <td className="py-2 pr-3">
                        {p.title || p.proposal?.title || t("Untitled proposal")}
                        {p.rationale || p.proposal?.rationale ? (
                          <p className="mt-0.5 max-w-md text-xs text-muted-foreground">
                            {(p.rationale || p.proposal?.rationale || "").slice(0, 160)}
                          </p>
                        ) : null}
                      </td>
                      <td className="py-2 pr-3">{p.kind}</td>
                      <td className="py-2 pr-3">
                        <ReportingStatusBadge status={p.status} />
                      </td>
                      <td className="py-2 pr-3">{p.evaluation_id > 0 ? `#${p.evaluation_id}` : "—"}</td>
                      <td className="py-2 pr-3 whitespace-nowrap">
                        {formatReportingDate(p.created_at)}
                        <p className="text-xs text-muted-foreground">{p.created_by}</p>
                      </td>
                      <td className="py-2 pr-3">
                        {p.rollback_revision_id > 0
                          ? t("Revision #{id}", { id: p.rollback_revision_id })
                          : t("Baseline")}
                      </td>
                      <td className="py-2 text-right">
                        <Button type="button" size="sm" variant="outline" asChild>
                          <Link prefetch={false} href={`/function/reporting/detail?id=${p.id}`}>
                            {t("Review")}
                          </Link>
                        </Button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          ) : null}
        </CardContent>
      </Card>
    </div>
  );
}
