"use client";

import type * as React from "react";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { t } from "@/i18n";
import { type ReportingTone, reportingStatusTone } from "@/lib/reporting-format";
import { cn } from "@/lib/utils";

const STATUS_LABELS: Record<string, string> = {
  pending: "Pending",
  approved: "Approved",
  rejected: "Rejected",
  approve: "Approved",
  reject: "Rejected",
  rollback: "Rollback",
  rollback_baseline: "Restore baseline",
  scored: "Scored",
  failed: "Failed",
  blocked: "Blocked",
  unavailable: "Unavailable",
  running: "Running",
  eligible: "Eligible",
  ineligible: "Ineligible",
  current: "Current",
  pass: "Passed",
  passed: "Passed",
  fail: "Failed",
  applied: "Applied",
  fallback: "Fallback",
  observed: "Observed",
  shadow: "Shadow",
  verified: "Verified",
  delivered: "Delivered",
  unknown: "Unknown",
};

function statusLabel(status: string): string {
  const raw = status.trim();
  const key = raw.toLowerCase();
  return t(STATUS_LABELS[key] ?? (raw || "Unknown"));
}

const TONE_CLASSES: Record<ReportingTone, string> = {
  pending: "border-amber-500/40 bg-amber-500/10 text-amber-700 dark:text-amber-300",
  ok: "border-emerald-500/40 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300",
  failed: "border-red-500/40 bg-red-500/10 text-red-700 dark:text-red-300",
  unavailable: "border-slate-500/40 bg-slate-500/10 text-slate-700 dark:text-slate-300",
  neutral: "border-border bg-muted text-muted-foreground",
};

export function ReportingStatusBadge({
  status,
  className,
  pending,
}: {
  status?: string | null;
  className?: string;
  pending?: boolean;
}) {
  const raw = (status ?? "").trim();
  const tone = reportingStatusTone(raw);
  return (
    <Badge
      variant="outline"
      className={cn(TONE_CLASSES[tone], pending && "animate-pulse", className)}
      aria-label={raw ? statusLabel(raw) : t("Unknown")}
    >
      {statusLabel(raw)}
    </Badge>
  );
}

export function ReportingErrorAlert({
  message,
  onRetry,
  retryLabel,
}: {
  message: string;
  onRetry?: () => void;
  retryLabel?: string;
}) {
  return (
    <div
      role="alert"
      className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-red-500/40 bg-red-500/10 px-3 py-2 text-sm text-red-700 dark:text-red-300"
    >
      <span>{message}</span>
      {onRetry ? (
        <Button type="button" size="sm" variant="outline" onClick={onRetry}>
          {retryLabel ?? t("Retry")}
        </Button>
      ) : null}
    </div>
  );
}

export function ReportingAccessDenied() {
  return (
    <div role="alert" className="rounded-xl border border-amber-500/40 bg-amber-500/10 p-4 text-sm">
      <p className="font-medium">{t("Reporting owner access required")}</p>
      <p className="mt-1 text-muted-foreground">{t("You do not have reporting owner access for this company.")}</p>
    </div>
  );
}

export function ReportingNotice({
  children,
  tone = "neutral",
}: {
  children: React.ReactNode;
  tone?: "neutral" | "warning" | "success";
}) {
  const cls =
    tone === "warning"
      ? "border-amber-500/40 bg-amber-500/10 text-amber-800 dark:text-amber-200"
      : tone === "success"
        ? "border-emerald-500/40 bg-emerald-500/10 text-emerald-800 dark:text-emerald-200"
        : "border-border bg-muted/40 text-muted-foreground";
  return (
    <div role="status" className={cn("rounded-lg border px-3 py-2 text-sm", cls)}>
      {children}
    </div>
  );
}
