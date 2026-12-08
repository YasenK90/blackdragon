"use client";

import * as React from "react";

import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import type { FindingEnrichment } from "@/lib/types";

// RichText renders an overlay field that may be a plain string or a JSON object of
// {paragraph|text|summary: ...} shapes produced by the AI enricher. Anything we cannot
// flatten is shown as compact JSON rather than dropped, so no analysis text is hidden.
function RichText({ value }: { value: unknown }) {
  if (value == null || value === "") return <p className="text-sm text-muted-foreground">{t("(empty)")}</p>;
  if (typeof value === "string") {
    return <p className="text-sm leading-relaxed whitespace-pre-wrap">{value}</p>;
  }
  if (typeof value === "object") {
    const obj = value as Record<string, unknown>;
    const flat = obj.paragraph ?? obj.text ?? obj.summary ?? obj.content;
    if (typeof flat === "string") {
      return <p className="text-sm leading-relaxed whitespace-pre-wrap">{flat}</p>;
    }
  }
  return (
    <pre className="max-h-[40vh] overflow-auto rounded-md bg-muted px-3 py-2 font-mono text-xs whitespace-pre-wrap">
      {JSON.stringify(value, null, 2)}
    </pre>
  );
}

// FindingEnrichmentPanel is a read-only view of the enrichment overlay. It never writes
// verification_status: the overlay is analysis on top of the finding, not a verdict.
export function FindingEnrichmentPanel({ findingId }: { findingId: string }) {
  const [loading, setLoading] = React.useState(true);
  const [err, setErr] = React.useState<string | null>(null);
  const [data, setData] = React.useState<FindingEnrichment | null>(null);

  React.useEffect(() => {
    let alive = true;
    setLoading(true);
    setErr(null);
    api
      .findingEnrichment(findingId)
      .then((d) => alive && setData(d))
      .catch((e) => alive && setErr(e instanceof Error ? e.message : String(e)))
      .finally(() => alive && setLoading(false));
    return () => {
      alive = false;
    };
  }, [findingId]);

  if (loading) {
    return (
      <Card>
        <CardHeader>
          <CardTitle className="text-sm">{t("Enrichment")}</CardTitle>
        </CardHeader>
        <CardContent>
          <Skeleton className="h-16 w-full" />
        </CardContent>
      </Card>
    );
  }
  if (err) {
    return (
      <Card>
        <CardHeader>
          <CardTitle className="text-sm">{t("Enrichment")}</CardTitle>
        </CardHeader>
        <CardContent>
          <p className="text-sm text-destructive">{err}</p>
        </CardContent>
      </Card>
    );
  }
  // No enrichment row yet (the enricher has not run): stay quiet rather than show an
  // empty card on every finding.
  if (!data) return null;

  const rows: { label: string; node: React.ReactNode }[] = [
    {
      label: t("CVSS"),
      node: (
        <span className="font-mono text-xs">
          {data.cvss_score ? data.cvss_score.toFixed(1) : "—"}
          {data.cvss_vector ? ` · ${data.cvss_vector}` : ""}
        </span>
      ),
    },
  ];
  if (data.module) rows.push({ label: t("Module"), node: <span className="text-sm">{data.module}</span> });
  if (data.source) rows.push({ label: t("Source"), node: <span className="text-sm">{data.source}</span> });

  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-sm">{t("Enrichment")}</CardTitle>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <div className="grid grid-cols-2 gap-x-4 gap-y-2 text-sm">
          {rows.map((r) => (
            <React.Fragment key={r.label}>
              <span className="text-muted-foreground">{r.label}</span>
              <span>{r.node}</span>
            </React.Fragment>
          ))}
        </div>
        <Section label={t("Description")} value={data.description} />
        <Section label={t("Test process")} value={data.test_process} />
        <Section label={t("Risk analysis")} value={data.risk_analysis} />
        <Section label={t("Remediation")} value={data.remediation} />
      </CardContent>
    </Card>
  );
}

function Section({ label, value }: { label: string; value: unknown }) {
  if (value == null || value === "" || (typeof value === "object" && Object.keys(value as object).length === 0)) {
    return null;
  }
  return (
    <div className="flex flex-col gap-1">
      <span className="text-xs font-medium text-muted-foreground">{label}</span>
      <RichText value={value} />
    </div>
  );
}
