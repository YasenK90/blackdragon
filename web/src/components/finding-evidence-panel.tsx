"use client";

import * as React from "react";

import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { apiFetch } from "@/lib/api-fetch";
import type { FindingEvidence } from "@/lib/types";

type Item = { evidence: FindingEvidence; url: string };

// EvidenceThumb fetches one JWT-protected evidence file with the bearer header and renders
// it from a blob URL. The API route is Bearer-only (no query token), so a bare <img src>
// would 401 — the fetch is how an authenticated image is shown.
function EvidenceThumb({ url, caption, step }: { url: string; caption: string; step: number }) {
  const [blob, setBlob] = React.useState<string | null>(null);
  const [err, setErr] = React.useState<string | null>(null);

  React.useEffect(() => {
    let alive = true;
    let made: string | null = null;
    // apiFetch prefixes /api; the served url already includes it, so strip the leading /api.
    const path = url.startsWith("/api") ? url.slice(4) : url;
    apiFetch(path)
      .then((r) => r.blob())
      .then((b) => {
        if (!alive) return;
        made = URL.createObjectURL(b);
        setBlob(made);
      })
      .catch((e) => alive && setErr(e instanceof Error ? e.message : String(e)));
    return () => {
      alive = false;
      if (made) URL.revokeObjectURL(made);
    };
  }, [url]);

  return (
    <figure className="flex flex-col gap-1">
      {err ? (
        <div className="rounded-md border border-dashed px-3 py-6 text-center text-xs text-destructive">{err}</div>
      ) : blob ? (
        // biome-ignore lint/performance/noImgElement: authenticated blob content, not a static asset.
        <a href={blob} target="_blank" rel="noreferrer">
          <img src={blob} alt={caption || t("Evidence")} className="max-h-64 rounded-md border object-contain" />
        </a>
      ) : (
        <Skeleton className="h-40 w-full" />
      )}
      <figcaption className="text-xs text-muted-foreground">
        {step > 0 ? t("Step {n}", { n: String(step) }) : t("Overview")}
        {caption ? ` · ${caption}` : ""}
      </figcaption>
    </figure>
  );
}

// FindingEvidencePanel is a read-only gallery of a finding's reproduction screenshots,
// grouped in display order (step, then sort order) by the backend.
export function FindingEvidencePanel({ findingId }: { findingId: string }) {
  const [loading, setLoading] = React.useState(true);
  const [err, setErr] = React.useState<string | null>(null);
  const [items, setItems] = React.useState<Item[]>([]);

  React.useEffect(() => {
    let alive = true;
    setLoading(true);
    setErr(null);
    api
      .findingEvidence(findingId)
      .then((d) => alive && setItems(d))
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
          <CardTitle className="text-sm">{t("Reproduction evidence")}</CardTitle>
        </CardHeader>
        <CardContent>
          <Skeleton className="h-24 w-full" />
        </CardContent>
      </Card>
    );
  }
  if (err) {
    return (
      <Card>
        <CardHeader>
          <CardTitle className="text-sm">{t("Reproduction evidence")}</CardTitle>
        </CardHeader>
        <CardContent>
          <p className="text-sm text-destructive">{err}</p>
        </CardContent>
      </Card>
    );
  }
  if (items.length === 0) return null;

  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-sm">{t("Reproduction evidence")}</CardTitle>
      </CardHeader>
      <CardContent>
        <div className="grid grid-cols-2 gap-3 md:grid-cols-3">
          {items.map((it) => (
            <EvidenceThumb
              key={it.evidence.id}
              url={it.url}
              caption={it.evidence.caption}
              step={it.evidence.step_index}
            />
          ))}
        </div>
      </CardContent>
    </Card>
  );
}
