"use client";

// Minimal reviewer-feedback form for one report snapshot (Phase 2 of the
// reporting-learning plan). Two rules it enforces in the UI, matching the
// server:
//   - a verdict that asserts a problem needs a reason;
//   - submission outcomes are shown apart from reviewer feedback, so a program
//     accepting a submission is never presented as "the writing was validated".

import * as React from "react";

import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/textarea";
import { t } from "@/i18n";
import { api, type ReportFeedback, type ReportFeedbackInput } from "@/lib/api";

const CATEGORIES = [
  { value: "accuracy", label: "Accuracy", verdicts: ["correct", "incorrect", "uncertain"] },
  { value: "clarity", label: "Clarity", verdicts: ["1", "2", "3", "4", "5"] },
  { value: "completeness", label: "Completeness", verdicts: ["1", "2", "3", "4", "5"] },
  { value: "evidence", label: "Evidence", verdicts: ["1", "2", "3", "4", "5"] },
  { value: "remediation", label: "Remediation", verdicts: ["1", "2", "3", "4", "5"] },
  { value: "presentation", label: "Presentation", verdicts: ["1", "2", "3", "4", "5"] },
  { value: "compliance", label: "Compliance", verdicts: ["pass", "fail", "unknown"] },
  { value: "sensitive_data", label: "Sensitive data", verdicts: ["present", "absent", "unknown"] },
] as const;

// VERDICTS_THAT_ASSERT_A_PROBLEM must carry a reason — the same set the server
// requires one for.
const VERDICTS_THAT_ASSERT_A_PROBLEM = new Set(["incorrect", "fail", "present"]);

export function ReportFeedbackForm({ taskId, snapshotId }: { taskId: string; snapshotId: number }) {
  const [category, setCategory] = React.useState<string>("accuracy");
  const [verdict, setVerdict] = React.useState<string>("correct");
  const [reason, setReason] = React.useState("");
  const [saving, setSaving] = React.useState(false);

  const verdicts = CATEGORIES.find((c) => c.value === category)?.verdicts ?? [];
  const needsReason = VERDICTS_THAT_ASSERT_A_PROBLEM.has(verdict);

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    if (needsReason && !reason.trim()) {
      toast.error(t("This verdict needs a reason"));
      return;
    }
    setSaving(true);
    try {
      await api.reportFeedbackPost(taskId, {
        snapshot_id: snapshotId,
        category: category as ReportFeedbackInput["category"],
        verdict,
        reason: reason.trim() || undefined,
      });
      toast.success(t("Feedback saved"));
      setReason("");
    } catch {
      toast.error(t("Could not save feedback"));
    } finally {
      setSaving(false);
    }
  }

  return (
    <form onSubmit={submit} className="flex flex-col gap-3">
      <div className="flex flex-wrap gap-2">
        <select
          aria-label={t("Dimension")}
          className="h-9 rounded-md border bg-background px-2 text-sm"
          value={category}
          onChange={(e) => {
            const next = e.target.value;
            setCategory(next);
            setVerdict(CATEGORIES.find((c) => c.value === next)?.verdicts[0] ?? "");
          }}
        >
          {CATEGORIES.map((c) => (
            <option key={c.value} value={c.value}>
              {t(c.label)}
            </option>
          ))}
        </select>
        <select
          aria-label={t("Verdict")}
          className="h-9 rounded-md border bg-background px-2 text-sm"
          value={verdict}
          onChange={(e) => setVerdict(e.target.value)}
        >
          {verdicts.map((v) => (
            <option key={v} value={v}>
              {t(v)}
            </option>
          ))}
        </select>
      </div>
      <Textarea
        aria-label={t("Reason")}
        placeholder={t("Why? Sensitive values are redacted before saving.")}
        value={reason}
        onChange={(e) => setReason(e.target.value)}
        rows={2}
      />
      <div>
        <Button size="sm" type="submit" disabled={saving}>
          {saving ? t("Saving…") : t("Save feedback")}
        </Button>
      </div>
    </form>
  );
}

// ReportReviewPanel shows the reviewer's feedback and, separately, the
// findings' submission outcomes. The two are never merged into one list.
export function ReportReviewPanel({ taskId }: { taskId: string }) {
  const [feedback, setFeedback] = React.useState<ReportFeedback[]>([]);
  const [outcomes, setOutcomes] = React.useState<{ finding_id: number; report_state: string }[]>([]);

  React.useEffect(() => {
    let active = true;
    api
      .reportReview(taskId)
      .then((r) => {
        if (!active) return;
        setFeedback(r.feedback ?? []);
        setOutcomes(r.submission_outcomes ?? []);
      })
      .catch(() => undefined);
    return () => {
      active = false;
    };
  }, [taskId]);

  return (
    <div className="flex flex-col gap-4">
      <section>
        <h4 className="mb-2 text-sm font-medium">{t("Reviewer feedback")}</h4>
        {feedback.length === 0 ? (
          <p className="text-sm text-muted-foreground">{t("No feedback yet")}</p>
        ) : (
          <ul className="flex flex-col gap-1 text-sm">
            {feedback.map((f) => (
              <li key={f.id}>
                <span className="font-medium">{f.category}</span>: {f.verdict}
                {f.reason ? ` — ${f.reason}` : ""}
                {f.redacted_count > 0 ? ` (${t("redacted")}: ${f.redacted_count})` : ""}
              </li>
            ))}
          </ul>
        )}
      </section>
      <section>
        {/* Not a verdict on the report's text: it is the program's decision. */}
        <h4 className="mb-2 text-sm font-medium">{t("Submission outcomes")}</h4>
        {outcomes.length === 0 ? (
          <p className="text-sm text-muted-foreground">{t("No submissions yet")}</p>
        ) : (
          <ul className="flex flex-col gap-1 text-sm">
            {outcomes.map((o) => (
              <li key={o.finding_id}>
                #{o.finding_id}: {o.report_state}
              </li>
            ))}
          </ul>
        )}
      </section>
    </div>
  );
}
