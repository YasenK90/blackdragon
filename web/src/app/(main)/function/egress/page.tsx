"use client";

import * as React from "react";

import { PlusIcon, RefreshCwIcon, ShieldIcon, Trash2Icon } from "lucide-react";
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
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import type { EgressStatus, ProxyPoolEntry, VpnStatus } from "@/lib/types";

// Egress configuration: how target traffic leaves the host. Two tabs —
// Proxies (the per-task proxy pool) and VPN (egress mode + WireGuard guidance).
// The pool feeds per-task sticky egress (custom HTTP tools, Bash env, WebFetch).
export default function EgressPage() {
  return (
    <div className="flex flex-col gap-4 p-4">
      <Tabs defaultValue="proxies">
        <TabsList>
          <TabsTrigger value="proxies">{t("Proxies")}</TabsTrigger>
          <TabsTrigger value="vpn">{t("VPN")}</TabsTrigger>
        </TabsList>
        <TabsContent value="proxies" className="mt-4">
          <ProxiesPanel />
        </TabsContent>
        <TabsContent value="vpn" className="mt-4">
          <VpnPanel />
        </TabsContent>
      </Tabs>
    </div>
  );
}

function ProxyHealth({ ok }: { ok: boolean | null }) {
  if (ok == null) {
    return <span className="text-muted-foreground">{t("unchecked")}</span>;
  }
  if (ok) {
    return <Badge className="bg-emerald-100 text-emerald-700">{t("ok")}</Badge>;
  }
  return (
    <Badge variant="outline" className="text-red-600">
      {t("dead")}
    </Badge>
  );
}

function ProxiesPanel() {
  const [entries, setEntries] = React.useState<ProxyPoolEntry[]>([]);
  const [egress, setEgress] = React.useState<EgressStatus | null>(null);
  const [loading, setLoading] = React.useState(true);
  const [testing, setTesting] = React.useState<number | null>(null);

  const load = React.useCallback(async () => {
    setLoading(true);
    try {
      const [pool, st] = await Promise.all([api.proxyPool(), api.egress()]);
      setEntries(pool);
      setEgress(st);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("Could not load proxies"));
    } finally {
      setLoading(false);
    }
  }, []);

  React.useEffect(() => {
    void load();
  }, [load]);

  async function toggle(e: ProxyPoolEntry) {
    try {
      await api.updateProxy(e.id, { enabled: !e.enabled });
      await load();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("Update failed"));
    }
  }

  async function remove(e: ProxyPoolEntry) {
    try {
      await api.deleteProxy(e.id);
      await load();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("Delete failed"));
    }
  }

  async function test(e: ProxyPoolEntry) {
    if (testing !== null) return;
    setTesting(e.id);
    try {
      const r = await api.testProxy(e.id);
      if (r.ok) {
        toast.success(t("Proxy {label} OK — egress {ip}", { label: e.label, ip: r.egress_ip }));
      } else {
        toast.error(t("Proxy {label} failed: {err}", { label: e.label, err: r.error || t("unreachable") }));
      }
      await load();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("Test failed"));
    } finally {
      setTesting(null);
    }
  }

  return (
    <Card>
      <CardHeader className="flex flex-row items-center justify-between">
        <div>
          <CardTitle>{t("Proxy pool")}</CardTitle>
          <CardDescription>
            {t("Candidate egress proxies. A task sticks to one healthy proxy for its whole run.")}
          </CardDescription>
        </div>
        <div className="flex gap-2">
          <Button variant="outline" onClick={() => void load()} disabled={loading}>
            <RefreshCwIcon className="size-4" />
            {t("Refresh")}
          </Button>
          <AddProxyDialog onAdded={load} />
        </div>
      </CardHeader>
      <CardContent className="flex flex-col gap-3">
        <div className="text-muted-foreground text-sm">
          {t("Active egress:")} <Badge variant="outline">{egress?.egress_mode ?? "direct"}</Badge>{" "}
          {egress?.proxy_set ? (
            <span className="font-mono">{egress.global_proxy}</span>
          ) : (
            <span>{t("(no global proxy set)")}</span>
          )}
        </div>
        {loading ? (
          <p className="text-muted-foreground text-sm">{t("Loading…")}</p>
        ) : entries.length === 0 ? (
          <p className="text-muted-foreground text-sm">
            {t("No proxies yet. Add one above (http/https/socks5, optional user:pass).")}
          </p>
        ) : (
          <table className="w-full text-sm">
            <thead>
              <tr className="text-muted-foreground border-b text-left">
                <th className="py-2">{t("Label")}</th>
                <th className="py-2">{t("Address")}</th>
                <th className="py-2">{t("Egress IP")}</th>
                <th className="py-2">{t("Health")}</th>
                <th className="py-2 text-right">{t("Actions")}</th>
              </tr>
            </thead>
            <tbody>
              {entries.map((e) => (
                <tr key={e.id} className="border-b last:border-0">
                  <td className="py-2">
                    {e.label}
                    {e.active && (
                      <Badge variant="outline" className="ml-1">
                        {t("global")}
                      </Badge>
                    )}
                  </td>
                  <td className="py-2 font-mono text-xs">{e.address}</td>
                  <td className="py-2 font-mono text-xs">{e.egress_ip ?? "—"}</td>
                  <td className="py-2">
                    <ProxyHealth ok={e.last_check_ok} />
                  </td>
                  <td className="py-2 text-right">
                    <div className="flex justify-end gap-2">
                      <Button size="sm" variant="outline" onClick={() => void test(e)} disabled={testing !== null}>
                        {testing === e.id ? t("Testing…") : t("Test")}
                      </Button>
                      <Button size="sm" variant="outline" onClick={() => void toggle(e)}>
                        {e.enabled ? t("Disable") : t("Enable")}
                      </Button>
                      <Button size="sm" variant="ghost" onClick={() => void remove(e)}>
                        <Trash2Icon className="size-4" />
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
  );
}

function AddProxyDialog({ onAdded }: { onAdded: () => void | Promise<void> }) {
  const [open, setOpen] = React.useState(false);
  const [label, setLabel] = React.useState("");
  const [address, setAddress] = React.useState("");
  const [busy, setBusy] = React.useState(false);

  const submit = async () => {
    if (!label.trim() || !address.trim()) {
      toast.error(t("Label and address are required"));
      return;
    }
    setBusy(true);
    try {
      await api.addProxy(label.trim(), address.trim());
      setLabel("");
      setAddress("");
      setOpen(false);
      await onAdded();
      toast.success(t("Proxy added"));
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("Add failed"));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Button>
          <PlusIcon className="size-4" />
          {t("Add proxy")}
        </Button>
      </DialogTrigger>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{t("Add a proxy")}</DialogTitle>
          <DialogDescription>
            {t("http, https or socks5, optionally with user:pass. The address is stored encrypted and shown masked.")}
          </DialogDescription>
        </DialogHeader>
        <div className="grid gap-3">
          <div className="grid gap-1">
            <Label htmlFor="px-label">{t("Label")}</Label>
            <Input id="px-label" value={label} onChange={(e) => setLabel(e.target.value)} placeholder="us-east-1" />
          </div>
          <div className="grid gap-1">
            <Label htmlFor="px-addr">{t("Address")}</Label>
            <Input
              id="px-addr"
              value={address}
              onChange={(e) => setAddress(e.target.value)}
              placeholder="socks5://user:pass@10.0.0.5:1080"
            />
          </div>
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={() => setOpen(false)} disabled={busy}>
            {t("Cancel")}
          </Button>
          <Button onClick={() => void submit()} disabled={busy}>
            {busy ? t("Adding…") : t("Add")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function VpnPanel() {
  const [mode, setMode] = React.useState<string>("direct");
  const [status, setStatus] = React.useState<VpnStatus | null>(null);
  const [config, setConfig] = React.useState("");
  const [loading, setLoading] = React.useState(true);
  const [busy, setBusy] = React.useState(false);

  const loadStatus = React.useCallback(async () => {
    try {
      setStatus(await api.vpnStatus());
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("Could not load VPN status"));
    }
  }, []);

  React.useEffect(() => {
    Promise.all([api.egress().then((s) => setMode(s.egress_mode)), loadStatus()])
      .catch((err) => {
        toast.error(err instanceof Error ? err.message : t("Could not load egress"));
      })
      .finally(() => setLoading(false));
  }, [loadStatus]);

  async function set(m: string) {
    try {
      await api.setEgressMode(m);
      setMode(m);
      toast.success(t("Egress mode set to {m}", { m }));
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("Could not set egress mode"));
    }
  }

  async function startVpn() {
    if (!config.trim()) {
      toast.error(t("Paste a WireGuard/Clash config first"));
      return;
    }
    setBusy(true);
    try {
      const r = await api.vpnStart(config);
      setConfig("");
      setStatus(r.status);
      toast.success(t("VPN started on port {p}", { p: String(r.port) }));
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("VPN start failed"));
      await loadStatus();
    } finally {
      setBusy(false);
    }
  }

  async function stopVpn() {
    setBusy(true);
    try {
      const r = await api.vpnStop();
      setStatus(r.status);
      toast.success(t("VPN stopped"));
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("VPN stop failed"));
    } finally {
      setBusy(false);
    }
  }

  const running = status?.running ?? false;
  return (
    <div className="flex flex-col gap-4">
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <ShieldIcon className="size-4" />
            {t("Egress mode")}
          </CardTitle>
          <CardDescription>
            {t("How target traffic leaves the host. The VPN switch below controls the WireGuard kernel.")}
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-wrap gap-2">
          {(["direct", "proxy", "vpn"] as const).map((m) => (
            <Button key={m} variant={mode === m ? "default" : "outline"} disabled={loading} onClick={() => void set(m)}>
              {m}
            </Button>
          ))}
        </CardContent>
      </Card>

      <Card>
        <CardHeader className="flex flex-row items-center justify-between">
          <div>
            <CardTitle>{t("WireGuard / Clash kernel")}</CardTitle>
            <CardDescription>
              {t(
                "Paste a WireGuard (or any Clash-format) config. Starting it routes all target traffic through the VPN.",
              )}
            </CardDescription>
          </div>
          {status && (
            <Badge variant="outline" className={running ? "text-emerald-600" : "text-muted-foreground"}>
              {!status.installed
                ? t("not installed")
                : running
                  ? t("running :{p}", { p: String(status.port) })
                  : t("stopped")}
            </Badge>
          )}
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          {!status?.installed && (
            <p className="text-sm text-amber-600">
              {t("The mihomo kernel is not installed on the server. Install it before starting a VPN.")}
            </p>
          )}
          <textarea
            value={config}
            onChange={(e) => setConfig(e.target.value)}
            rows={7}
            disabled={busy || running || !status?.installed}
            className="w-full rounded-md border bg-background px-2 py-1 font-mono text-xs"
            placeholder={"proxies:\n  - name: wg\n    type: wireguard\n    server: 1.2.3.4\n    ..."}
          />
          <div className="flex flex-wrap gap-2">
            <Button onClick={() => void startVpn()} disabled={busy || running || !status?.installed}>
              {busy ? t("Working…") : t("Start VPN")}
            </Button>
            <Button variant="outline" onClick={() => void stopVpn()} disabled={busy || !running}>
              {t("Stop VPN")}
            </Button>
            <Button variant="ghost" onClick={() => void loadStatus()} disabled={busy}>
              {t("Refresh")}
            </Button>
          </div>
          {status && (status.outbound || (status.nodes && status.nodes.length > 0)) && (
            <p className="text-muted-foreground text-xs">
              {t("Outbound: {o}", { o: status.outbound || "—" })}
              {status.nodes && status.nodes.length > 0 ? ` · ${status.nodes.join(", ")}` : ""}
            </p>
          )}
          {status?.last_error && <p className="text-xs text-red-600">{status.last_error}</p>}
        </CardContent>
      </Card>
    </div>
  );
}
