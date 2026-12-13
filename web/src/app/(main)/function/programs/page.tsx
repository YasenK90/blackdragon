"use client";

import * as React from "react";

import Link from "next/link";

import { DollarSignIcon, FileTextIcon, PlusIcon, ShieldXIcon, Trash2Icon } from "lucide-react";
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
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import type { ProgramInput, ProgramMeta } from "@/lib/types";

// Bug-bounty programs (the tweet's "3,636 program records"): a program is a company
// with scope + exclusions + payout/rules. The live HackerOne/Bugcrowd client is a
// later increment; this page imports from an inline program payload you paste, which
// exercises the whole path end-to-end today.
export default function ProgramsPage() {
  const [programs, setPrograms] = React.useState<ProgramMeta[]>([]);
  const [loading, setLoading] = React.useState(true);

  const load = React.useCallback(async () => {
    setLoading(true);
    try {
      setPrograms(await api.programs());
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("Could not load programs"));
    } finally {
      setLoading(false);
    }
  }, []);

  React.useEffect(() => {
    void load();
  }, [load]);

  async function remove(companyID: number) {
    try {
      await api.deleteCompany(companyID, true);
      setPrograms((prev) => prev.filter((p) => p.company_id !== companyID));
      toast.success(t("Program removed"));
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("Delete failed"));
    }
  }

  return (
    <div className="flex flex-col gap-4 p-4">
      <Card>
        <CardHeader className="flex flex-row items-center justify-between">
          <div>
            <CardTitle>{t("Programs")}</CardTitle>
            <CardDescription>{t("Imported bug-bounty programs: scope, exclusions, payout and rules.")}</CardDescription>
          </div>
          <div className="flex gap-2">
            <Button variant="outline" onClick={() => void load()} disabled={loading}>
              {t("Refresh")}
            </Button>
            <ImportProgramDialog onImported={load} />
          </div>
        </CardHeader>
        <CardContent>
          {loading ? (
            <p className="text-muted-foreground text-sm">{t("Loading…")}</p>
          ) : programs.length === 0 ? (
            <p className="text-muted-foreground text-sm">
              {t("No programs yet. Use Import program to add one from an inline payload.")}
            </p>
          ) : (
            <table className="w-full text-sm">
              <thead>
                <tr className="text-muted-foreground border-b text-left">
                  <th className="py-2">{t("Program")}</th>
                  <th className="py-2">{t("Platform")}</th>
                  <th className="py-2">{t("Payout")}</th>
                  <th className="py-2">{t("Rules")}</th>
                  <th className="py-2 text-right">{t("Actions")}</th>
                </tr>
              </thead>
              <tbody>
                {programs.map((p) => (
                  <tr key={p.company_id} className="border-b align-top last:border-0">
                    <td className="py-2">
                      <Link
                        href={`/function/programs/detail?id=${p.company_id}`}
                        className="font-medium hover:underline"
                      >
                        {p.name}
                      </Link>
                      <div className="text-muted-foreground font-mono text-[11px]">{p.handle}</div>
                    </td>
                    <td className="py-2">{p.platform || "—"}</td>
                    <td className="py-2 whitespace-nowrap">
                      <span className="inline-flex items-center gap-1">
                        <DollarSignIcon className="size-3 text-muted-foreground" />
                        {p.reward_min}–{p.reward_max}
                      </span>
                    </td>
                    <td className="max-w-[22rem] py-2 text-xs text-muted-foreground">
                      <span className="line-clamp-2">{p.rules || "—"}</span>
                    </td>
                    <td className="py-2 text-right">
                      <AlertDialog>
                        <AlertDialogTrigger asChild>
                          <Button size="sm" variant="ghost">
                            <Trash2Icon className="size-4" />
                            {t("Remove")}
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
                            <AlertDialogAction onClick={() => void remove(p.company_id)}>
                              {t("Remove")}
                            </AlertDialogAction>
                          </AlertDialogFooter>
                        </AlertDialogContent>
                      </AlertDialog>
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

// ImportProgramDialog imports from an inline program payload (JSON). Scope targets
// and exclusions are plain text lines; the server normalizes and rejects over-broad
// input, reporting anything refused.
function ImportProgramDialog({ onImported }: { onImported: () => void | Promise<void> }) {
  const [open, setOpen] = React.useState(false);
  const [handle, setHandle] = React.useState("");
  const [name, setName] = React.useState("");
  const [platform, setPlatform] = React.useState("manual");
  const [inScope, setInScope] = React.useState("");
  const [excluded, setExcluded] = React.useState("");
  const [rewardMin, setRewardMin] = React.useState("0");
  const [rewardMax, setRewardMax] = React.useState("0");
  const [rules, setRules] = React.useState("");
  const [busy, setBusy] = React.useState(false);

  const reset = () => {
    setHandle("");
    setName("");
    setPlatform("manual");
    setInScope("");
    setExcluded("");
    setRewardMin("0");
    setRewardMax("0");
    setRules("");
  };

  const lines = (s: string) =>
    s
      .split("\n")
      .map((l) => l.trim())
      .filter(Boolean);

  const submit = async () => {
    if (!handle.trim() || lines(inScope).length === 0) {
      toast.error(t("A handle and at least one in-scope line are required"));
      return;
    }
    const program: ProgramInput = {
      Handle: handle.trim(),
      Name: name.trim() || handle.trim(),
      Platform: platform.trim() || "manual",
      InScope: lines(inScope),
      Excluded: lines(excluded),
      RewardMin: Number(rewardMin) || 0,
      RewardMax: Number(rewardMax) || 0,
      Rules: rules.trim(),
    };
    setBusy(true);
    try {
      const res = await api.importProgram(program);
      const notes = res.Report ?? [];
      if (res.CompanyID === 0) {
        toast.error(notes[0] || t("Program imported no in-scope assets"));
      } else {
        toast.success(
          t("Imported {name}: {scope} scope, {excl} excluded", {
            name: handle.trim(),
            scope: String(res.Scope),
            excl: String(res.Excluded),
          }),
        );
        if (notes.length > 0) {
          toast.message(t("Import notes"), { description: notes.slice(0, 6).join(" · ") });
        }
        reset();
        setOpen(false);
        await onImported();
      }
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("Import failed"));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Button>
          <PlusIcon className="size-4" />
          {t("Import program")}
        </Button>
      </DialogTrigger>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <FileTextIcon className="size-4" />
            {t("Import a program")}
          </DialogTitle>
          <DialogDescription>
            {t(
              "Paste a program's scope. One target per line (domain, CIDR, or URL). Exclusions are one host pattern per line. Over-broad lines (e.g. *) are rejected and reported.",
            )}
          </DialogDescription>
        </DialogHeader>
        <div className="grid gap-3">
          <div className="grid grid-cols-2 gap-2">
            <div className="grid gap-1">
              <Label htmlFor="prog-handle">{t("Handle")}</Label>
              <Input id="prog-handle" value={handle} onChange={(e) => setHandle(e.target.value)} placeholder="acme" />
            </div>
            <div className="grid gap-1">
              <Label htmlFor="prog-platform">{t("Platform")}</Label>
              <Input
                id="prog-platform"
                value={platform}
                onChange={(e) => setPlatform(e.target.value)}
                placeholder="h1"
              />
            </div>
          </div>
          <div className="grid gap-1">
            <Label htmlFor="prog-name">{t("Display name (optional)")}</Label>
            <Input id="prog-name" value={name} onChange={(e) => setName(e.target.value)} placeholder="Acme Corp" />
          </div>
          <div className="grid gap-1">
            <Label htmlFor="prog-scope">{t("In-scope targets (one per line)")}</Label>
            <textarea
              id="prog-scope"
              value={inScope}
              onChange={(e) => setInScope(e.target.value)}
              rows={4}
              className="rounded-md border bg-background px-2 py-1 font-mono text-xs"
              placeholder={"acme.example\napi.acme.example\n10.1.0.0/16"}
            />
          </div>
          <div className="grid gap-1">
            <Label htmlFor="prog-excl" className="flex items-center gap-1">
              <ShieldXIcon className="size-3" />
              {t("Exclusions (one pattern per line)")}
            </Label>
            <textarea
              id="prog-excl"
              value={excluded}
              onChange={(e) => setExcluded(e.target.value)}
              rows={2}
              className="rounded-md border bg-background px-2 py-1 font-mono text-xs"
              placeholder={"*.dev.acme.example"}
            />
          </div>
          <div className="grid grid-cols-2 gap-2">
            <div className="grid gap-1">
              <Label htmlFor="prog-min">{t("Reward min (USD)")}</Label>
              <Input id="prog-min" type="number" value={rewardMin} onChange={(e) => setRewardMin(e.target.value)} />
            </div>
            <div className="grid gap-1">
              <Label htmlFor="prog-max">{t("Reward max (USD)")}</Label>
              <Input id="prog-max" type="number" value={rewardMax} onChange={(e) => setRewardMax(e.target.value)} />
            </div>
          </div>
          <div className="grid gap-1">
            <Label htmlFor="prog-rules">{t("Rules / brief (optional)")}</Label>
            <textarea
              id="prog-rules"
              value={rules}
              onChange={(e) => setRules(e.target.value)}
              rows={2}
              className="rounded-md border bg-background px-2 py-1 text-xs"
              placeholder={t("e.g. no DoS, test accounts only")}
            />
          </div>
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={() => setOpen(false)} disabled={busy}>
            {t("Cancel")}
          </Button>
          <Button onClick={() => void submit()} disabled={busy}>
            {busy ? t("Importing…") : t("Import")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
