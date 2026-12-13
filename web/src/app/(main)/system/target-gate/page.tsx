"use client";

import * as React from "react";

import { PlusIcon, RefreshCwIcon, ShieldOffIcon, Trash2Icon } from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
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
import type { TargetExemption } from "@/lib/types";

// Target-gate exemptions: exact host:port pairs the gate lets through WITHOUT the
// per-request approval. This is the management surface for GET/PUT
// /api/target-gate/exemptions. Edits replace the whole stored list.
export default function TargetGatePage() {
  const [exemptions, setExemptions] = React.useState<TargetExemption[]>([]);
  const [derived, setDerived] = React.useState<TargetExemption[]>([]);
  const [digest, setDigest] = React.useState("");
  const [loading, setLoading] = React.useState(true);
  const [saving, setSaving] = React.useState(false);

  const load = React.useCallback(async () => {
    setLoading(true);
    try {
      const r = await api.targetGateExemptions();
      setExemptions(r.exemptions ?? []);
      setDerived(r.derived ?? []);
      setDigest(r.digest);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("Could not load exemptions"));
    } finally {
      setLoading(false);
    }
  }, []);

  React.useEffect(() => {
    void load();
  }, [load]);

  async function save(next: TargetExemption[]) {
    setSaving(true);
    try {
      const r = await api.setTargetGateExemptions(next);
      setExemptions(r.exemptions ?? next);
      toast.success(t("Exemptions saved"));
      await load();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("Save failed"));
    } finally {
      setSaving(false);
    }
  }

  function removeAt(i: number) {
    void save(exemptions.filter((_, idx) => idx !== i));
  }

  return (
    <div className="flex flex-col gap-4 p-4">
      <Card>
        <CardHeader className="flex flex-row items-center justify-between">
          <div>
            <CardTitle className="flex items-center gap-2">
              <ShieldOffIcon className="size-4" />
              {t("Target-gate exemptions")}
            </CardTitle>
            <CardDescription>
              {t(
                "Exact host:port targets the gate allows without per-request approval. Every other target still needs approval.",
              )}
            </CardDescription>
          </div>
          <div className="flex gap-2">
            <Button variant="outline" onClick={() => void load()} disabled={loading}>
              <RefreshCwIcon className="size-4" />
              {t("Refresh")}
            </Button>
            <AddExemptionDialog disabled={saving} onAdd={(e) => void save([...exemptions, e])} />
          </div>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          {loading ? (
            <p className="text-muted-foreground text-sm">{t("Loading…")}</p>
          ) : exemptions.length === 0 ? (
            <p className="text-muted-foreground text-sm">{t("No exemptions. All targets need approval.")}</p>
          ) : (
            <table className="w-full text-sm">
              <thead>
                <tr className="text-muted-foreground border-b text-left">
                  <th className="py-2">{t("Host")}</th>
                  <th className="py-2">{t("Port")}</th>
                  <th className="py-2">{t("Note")}</th>
                  <th className="py-2 text-right">{t("Actions")}</th>
                </tr>
              </thead>
              <tbody>
                {exemptions.map((e, i) => (
                  <tr key={`${e.host}:${e.port}:${i}`} className="border-b last:border-0">
                    <td className="py-1.5 font-mono text-xs">{e.host}</td>
                    <td className="py-1.5 font-mono text-xs">{e.port}</td>
                    <td className="text-muted-foreground py-1.5 text-xs">{e.note || "—"}</td>
                    <td className="py-1.5 text-right">
                      <Button size="sm" variant="ghost" onClick={() => removeAt(i)} disabled={saving}>
                        <Trash2Icon className="size-4" />
                      </Button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
          <p className="text-muted-foreground text-xs">{t("Last changed: {d}", { d: digest || "—" })}</p>
          {derived.length > 0 && (
            <div className="flex flex-wrap items-center gap-1">
              <span className="text-muted-foreground text-xs">{t("Derived:")}</span>
              {derived.map((d, i) => (
                <Badge key={`${d.host}:${d.port}:${i}`} variant="outline" className="font-mono text-[11px]">
                  {d.host}:{d.port}
                </Badge>
              ))}
            </div>
          )}
        </CardContent>
      </Card>
    </div>
  );
}

function AddExemptionDialog({ onAdd, disabled }: { onAdd: (e: TargetExemption) => void; disabled?: boolean }) {
  const [open, setOpen] = React.useState(false);
  const [host, setHost] = React.useState("");
  const [port, setPort] = React.useState("443");
  const [note, setNote] = React.useState("");

  const submit = () => {
    const p = Number(port);
    if (!host.trim() || !Number.isInteger(p) || p <= 0 || p > 65535) {
      toast.error(t("A host and a valid port (1–65535) are required"));
      return;
    }
    onAdd({ host: host.trim(), port: p, note: note.trim() || undefined });
    setHost("");
    setNote("");
    setOpen(false);
  };

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Button disabled={disabled}>
          <PlusIcon className="size-4" />
          {t("Add exemption")}
        </Button>
      </DialogTrigger>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{t("Add an exemption")}</DialogTitle>
          <DialogDescription>
            {t("An exact host and port the gate will allow without approval. Prefer a narrow target.")}
          </DialogDescription>
        </DialogHeader>
        <div className="grid gap-3">
          <div className="grid gap-1">
            <Label htmlFor="ex-host">{t("Host")}</Label>
            <Input id="ex-host" value={host} onChange={(e) => setHost(e.target.value)} placeholder="api.example.com" />
          </div>
          <div className="grid gap-1">
            <Label htmlFor="ex-port">{t("Port")}</Label>
            <Input id="ex-port" type="number" value={port} onChange={(e) => setPort(e.target.value)} />
          </div>
          <div className="grid gap-1">
            <Label htmlFor="ex-note">{t("Note (optional)")}</Label>
            <Input id="ex-note" value={note} onChange={(e) => setNote(e.target.value)} />
          </div>
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={() => setOpen(false)}>
            {t("Cancel")}
          </Button>
          <Button onClick={submit}>{t("Add")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
