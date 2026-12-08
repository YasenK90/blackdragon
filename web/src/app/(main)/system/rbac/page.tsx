"use client";

import * as React from "react";

import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import type { AuditLog, RbacAccess, RbacRole } from "@/lib/api";

// Role and audit view (ported from RedDragon). Identity itself is managed by
// OG's account system; this page shows the role catalog and the platform audit
// trail so operators can see who holds what and what happened.
export default function RbacPage() {
  const [me, setMe] = React.useState<RbacAccess | null>(null);
  const [roles, setRoles] = React.useState<RbacRole[]>([]);
  const [logs, setLogs] = React.useState<AuditLog[]>([]);
  const [loading, setLoading] = React.useState(true);

  React.useEffect(() => {
    (async () => {
      try {
        const [meRes, rolesRes, logsRes] = await Promise.all([
          api.rbacMe(),
          api.rbacRoles(),
          api.auditLogs(50),
        ]);
        setMe(meRes);
        setRoles(rolesRes.roles ?? []);
        setLogs(logsRes.logs ?? []);
      } catch (err) {
        toast.error(err instanceof Error ? err.message : t("Could not load access data"));
      } finally {
        setLoading(false);
      }
    })();
  }, []);

  return (
    <div className="flex flex-col gap-4 p-4">
      <Card>
        <CardHeader>
          <CardTitle>{t("Access")}</CardTitle>
          <CardDescription>
            {t("Your roles and the platform role catalog.")}
          </CardDescription>
        </CardHeader>
        <CardContent>
          {loading ? (
            <p className="text-muted-foreground text-sm">{t("Loading…")}</p>
          ) : (
            <>
              {me && (
                <p className="mb-3 text-sm">
                  {t("Signed in as")} <strong>{me.user.display_name || me.user.username}</strong>{" "}
                  <span className="text-muted-foreground">({me.scope})</span>
                </p>
              )}
              <div className="flex flex-wrap gap-2">
                {roles.map((role) => (
                  <Badge key={role.id} variant={role.is_system ? "default" : "outline"}>
                    {role.name}
                  </Badge>
                ))}
              </div>
            </>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>{t("Audit log")}</CardTitle>
          <CardDescription>{t("Recent platform events.")}</CardDescription>
        </CardHeader>
        <CardContent>
          {loading ? (
            <p className="text-muted-foreground text-sm">{t("Loading…")}</p>
          ) : logs.length === 0 ? (
            <p className="text-muted-foreground text-sm">{t("No audit events yet.")}</p>
          ) : (
            <table className="w-full text-sm">
              <thead>
                <tr className="text-muted-foreground border-b text-left">
                  <th className="py-2">{t("Time")}</th>
                  <th className="py-2">{t("Actor")}</th>
                  <th className="py-2">{t("Category")}</th>
                  <th className="py-2">{t("Action")}</th>
                  <th className="py-2">{t("Result")}</th>
                  <th className="py-2">{t("Detail")}</th>
                </tr>
              </thead>
              <tbody>
                {logs.map((log) => (
                  <tr key={log.id} className="border-b last:border-0">
                    <td className="py-2 whitespace-nowrap">{new Date(log.created_at).toLocaleString()}</td>
                    <td className="py-2 font-mono text-xs">{log.actor}</td>
                    <td className="py-2">{log.category}</td>
                    <td className="py-2">{log.action}</td>
                    <td className="py-2">
                      <Badge variant={log.result === "success" ? "default" : "destructive"}>
                        {log.result}
                      </Badge>
                    </td>
                    <td className="text-muted-foreground py-2">{log.message}</td>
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
