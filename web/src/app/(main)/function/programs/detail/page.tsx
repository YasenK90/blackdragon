"use client";

import * as React from "react";

import Link from "next/link";
import { useSearchParams } from "next/navigation";

import { ArrowLeftIcon, DollarSignIcon, SaveIcon, ShieldXIcon, Trash2Icon } from "lucide-react";
import { toast } from "sonner";

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import type { ProgramDetail } from "@/lib/types";

// One imported program: its scope, exclusions, payout and rules. Exclusions are
// enforced at the target gate, so this is the only place to see or fix them.
export default function ProgramDetailPage() {
  return (
    <React.Suspense fallback={null}>
      <ProgramDetailInner />
    </React.Suspense>
  );
}

function ProgramDetailInner() {
  const params = useSearchParams();
  const id = Number(params.get("id") || 0);
  const [data, setData] = React.useState<ProgramDetail | null>(null);
  const [loading, setLoading] = React.useState(true);
  const [exclText, setExclText] = React.useState("");
  const [saving, setSaving] = React.useState(false);

  const load = React.useCallback(async () => {
    if (!id) {
      setLoading(false);
      return;
    }
    setLoading(true);
    try {
      const d = await api.programDetail(id);
      setData(d);
      setExclText((d.exclusions ?? []).join("\n"));
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("Could not load program"));
    } finally {
      setLoading(false);
    }
  }, [id]);

  React.useEffect(() => {
    void load();
  }, [load]);

  const lines = (s: string) =>
    s
      .split("\n")
      .map((l) => l.trim())
      .filter(Boolean);

  async function saveExclusions() {
    if (!id) return;
    setSaving(true);
    try {
      const res = await api.setProgramExclusions(id, lines(exclText));
      setData((prev) => (prev ? { ...prev, exclusions: res.exclusions } : prev));
      setExclText((res.exclusions ?? []).join("\n"));
      toast.success(t("Exclusions saved"));
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("Save failed"));
    } finally {
      setSaving(false);
    }
  }

  async function remove() {
    if (!id) return;
    try {
      await api.deleteCompany(id, true);
      toast.success(t("Program removed"));
      window.location.href = "/function/programs";
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("Delete failed"));
    }
  }

  if (loading) {
    return <p className="text-muted-foreground p-4 text-sm">{t("Loading…")}</p>;
  }
  if (!data) {
    return (
      <div className="p-4">
        <p className="text-muted-foreground text-sm">{t("Program not found.")}</p>
        <Button asChild variant="outline" className="mt-3">
          <Link href="/function/programs">
            <ArrowLeftIcon className="size-4" />
            {t("Back to Programs")}
          </Link>
        </Button>
      </div>
    );
  }

  const p = data.program;
  return (
    <div className="flex flex-col gap-4 p-4">
      <div className="flex items-center justify-between">
        <Button asChild variant="ghost" size="sm">
          <Link href="/function/programs">
            <ArrowLeftIcon className="size-4" />
            {t("Programs")}
          </Link>
        </Button>
        <AlertDialog>
          <AlertDialogTrigger asChild>
            <Button variant="ghost" size="sm">
              <Trash2Icon className="size-4" />
              {t("Remove program")}
            </Button>
          </AlertDialogTrigger>
          <AlertDialogContent>
            <AlertDialogHeader>
              <AlertDialogTitle>{t("Remove {name}?", { name: p.name })}</AlertDialogTitle>
              <AlertDialogDescription>
                {t("This deletes the program AND its imported assets and scope. This cannot be undone.")}
              </AlertDialogDescription>
            </AlertDialogHeader>
            <AlertDialogFooter>
              <AlertDialogCancel>{t("Cancel")}</AlertDialogCancel>
              <AlertDialogAction onClick={() => void remove()}>{t("Remove")}</AlertDialogAction>
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>
      </div>

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            {p.name}
            <Badge variant="outline" className="font-mono text-[11px]">
              {p.handle}
            </Badge>
          </CardTitle>
          <CardDescription className="flex flex-wrap items-center gap-3">
            <span>{p.platform || "—"}</span>
            <span className="inline-flex items-center gap-1">
              <DollarSignIcon className="size-3" />
              {p.reward_min}–{p.reward_max}
            </span>
          </CardDescription>
        </CardHeader>
        {p.rules ? (
          <CardContent>
            <p className="text-muted-foreground text-sm whitespace-pre-wrap">{p.rules}</p>
          </CardContent>
        ) : null}
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>{t("Scope")}</CardTitle>
          <CardDescription>{t("{count} in-scope targets", { count: data.scope.length })}</CardDescription>
        </CardHeader>
        <CardContent>
          {data.scope.length === 0 ? (
            <p className="text-muted-foreground text-sm">{t("No scope rows.")}</p>
          ) : (
            <table className="w-full text-sm">
              <thead>
                <tr className="text-muted-foreground border-b text-left">
                  <th className="py-2">{t("Kind")}</th>
                  <th className="py-2">{t("Value")}</th>
                </tr>
              </thead>
              <tbody>
                {data.scope.map((s, i) => (
                  <tr key={`${s.kind}:${s.value}:${i}`} className="border-b last:border-0">
                    <td className="py-1.5">
                      <Badge variant="outline">{s.kind}</Badge>
                    </td>
                    <td className="py-1.5 font-mono text-xs">{s.value}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader className="flex flex-row items-center justify-between">
          <div>
            <CardTitle className="flex items-center gap-2">
              <ShieldXIcon className="size-4" />
              {t("Exclusions")}
            </CardTitle>
            <CardDescription>
              {t(
                "Hosts the target gate refuses, one pattern per line (*.x or exact). Over-broad patterns are rejected.",
              )}
            </CardDescription>
          </div>
          <Button onClick={() => void saveExclusions()} disabled={saving}>
            <SaveIcon className="size-4" />
            {saving ? t("Saving…") : t("Save")}
          </Button>
        </CardHeader>
        <CardContent>
          <textarea
            value={exclText}
            onChange={(e) => setExclText(e.target.value)}
            rows={5}
            className="w-full rounded-md border bg-background px-2 py-1 font-mono text-xs"
            placeholder={"*.dev.example\ninternal.example"}
          />
        </CardContent>
      </Card>
    </div>
  );
}
