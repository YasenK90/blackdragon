// Display helpers for the owner reporting-learning dashboard. Pure functions so
// unavailable values are never silently rendered as zero.

export function formatPercent(value: number | null | undefined): string {
  if (value == null || !Number.isFinite(value)) return "";
  return `${(value * 100).toFixed(1)}%`;
}

export function formatLatencyMs(value: number | null | undefined): string {
  if (value == null || !Number.isFinite(value)) return "";
  if (value >= 1000) return `${(value / 1000).toFixed(2)} s`;
  return `${Math.round(value)} ms`;
}

export function formatWholeNumber(value: number | null | undefined): string {
  if (value == null || !Number.isFinite(value)) return "";
  return Math.round(value).toLocaleString("en-US");
}

export function formatCostMicros(value: number | null | undefined): string {
  if (value == null || !Number.isFinite(value)) return "";
  return `$${(value / 1_000_000).toFixed(4)}`;
}

export function formatReportingDate(value: string | null | undefined): string {
  if (!value) return "";
  const d = new Date(value);
  if (Number.isNaN(d.getTime())) return value;
  return d.toLocaleString();
}

export function formatReportingDay(value: string | null | undefined): string {
  if (!value) return "";
  const d = new Date(value);
  if (Number.isNaN(d.getTime())) return value;
  return d.toLocaleDateString();
}

export function reportingErrorMessage(err: unknown): string {
  if (err && typeof err === "object" && "message" in err) {
    const message = (err as { message?: unknown }).message;
    if (typeof message === "string" && message.trim()) return message;
  }
  return "Request failed";
}

export type ReportingTone = "pending" | "ok" | "failed" | "unavailable" | "neutral";

const STATUS_TONE: Record<string, ReportingTone> = {
  pending: "pending",
  running: "pending",
  evaluating: "pending",
  approved: "ok",
  scored: "ok",
  pass: "ok",
  passed: "ok",
  ok: "ok",
  applied: "ok",
  observed: "ok",
  shadow: "ok",
  verified: "ok",
  delivered: "ok",
  success: "ok",
  eligible: "ok",
  current: "ok",
  rejected: "failed",
  failed: "failed",
  fail: "failed",
  blocked: "failed",
  mismatch: "failed",
  error: "failed",
  ineligible: "failed",
  unavailable: "unavailable",
  unknown: "unavailable",
  missing: "unavailable",
  unverified: "unavailable",
};

export function reportingStatusTone(status: string | null | undefined): ReportingTone {
  return STATUS_TONE[(status ?? "").trim().toLowerCase()] ?? "neutral";
}

const ACTION_LABELS: Record<string, string> = {
  approve: "Approve",
  reject: "Reject",
  rollback: "Rollback",
  rollback_baseline: "Restore baseline",
};

export function reportingActionLabel(action: string): string {
  return ACTION_LABELS[action] ?? action;
}
