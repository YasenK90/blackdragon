"use client";

import * as React from "react";

import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import type { ReportRecord } from "@/lib/api";

// Deliverable reports (ported from RedDragon). This is the DOCX report
// register — reports generated per task and kept for download. It is distinct
// from the per-task markdown quick-view on the Tasks page.
export default function ReportsPage() {
  const [reports, setReports] = React.useState<ReportRecord[]>([]);
  const [loading, setLoading] = React.useState(true);

  const load = React.useCallback(async () => {
    setLoading(true);
    try {
      const res = await api.reports();
      setReports(res.reports ?? []);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("Could not load reports"));
    } finally {
      setLoading(false);
    }
  }, []);

  React.useEffect(() => {
    void load();
  }, [load]);

  async function remove(id: number) {
    try {
      await api.deleteReport(id);
      setReports((prev) => prev.filter((r) => r.id !== id));
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("Delete failed"));
    }
  }

  return (
    <div className="flex flex-col gap-4 p-4">
      <Card>
        <CardHeader className="flex flex-row items-center justify-between">
          <div>
            <CardTitle>{t("Reports")}</CardTitle>
            <CardDescription>
              {t("Generated deliverable reports, kept for download.")}
            </CardDescription>
          </div>
          <Button variant="outline" onClick={() => void load()} disabled={loading}>
            {t("Refresh")}
          </Button>
        </CardHeader>
        <CardContent>
          {loading ? (
            <p className="text-muted-foreground text-sm">{t("Loading…")}</p>
          ) : reports.length === 0 ? (
            <p className="text-muted-foreground text-sm">
              {t("No reports yet. Generate one from a task.")}
            </p>
          ) : (
            <table className="w-full text-sm">
              <thead>
                <tr className="text-muted-foreground border-b text-left">
                  <th className="py-2">{t("Task")}</th>
                  <th className="py-2">{t("File")}</th>
                  <th className="py-2">{t("Company")}</th>
                  <th className="py-2">{t("Created")}</th>
                  <th className="py-2 text-right">{t("Actions")}</th>
                </tr>
              </thead>
              <tbody>
                {reports.map((r) => (
                  <tr key={r.id} className="border-b last:border-0">
                    <td className="py-2 font-mono text-xs">{r.task_desc || r.task_id}</td>
                    <td className="py-2">{r.filename}</td>
                    <td className="py-2">{r.company}</td>
                    <td className="py-2 whitespace-nowrap">{new Date(r.created_at).toLocaleString()}</td>
                    <td className="py-2 text-right">
                      <div className="flex justify-end gap-2">
                        <Button size="sm" variant="outline" asChild>
                          <a href={api.downloadReport(r.id)}>{t("Download")}</a>
                        </Button>
                        <Button size="sm" variant="ghost" onClick={() => void remove(r.id)}>
                          {t("Delete")}
                        </Button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
