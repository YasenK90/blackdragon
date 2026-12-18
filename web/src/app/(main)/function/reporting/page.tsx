"use client";

import * as React from "react";

import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { t } from "@/i18n";
import { useActiveCompanyID } from "@/stores/company/company-store";

import { ReportingDraftEvaluation } from "./_components/draft-evaluation";
import { ReportingOverview } from "./_components/overview";
import { ReportingReviewQueue } from "./_components/review-queue";

// Owner reporting-learning dashboard (Phase 10A). The sidebar company scope is
// mandatory: there is no shared "all companies" view because owner authority
// and every reporting payload are company-scoped. Switching company remounts
// the workspace (keyed by companyId), clearing all cached data immediately.
export default function ReportingPage() {
  const companyId = useActiveCompanyID();

  return (
    <div className="flex flex-col gap-4 p-4">
      <div>
        <h1 className="text-lg font-semibold">{t("Reporting learning")}</h1>
        <p className="text-sm text-muted-foreground">
          {t(
            "Named owners review evaluations, approve or reject proposals, and inspect reliability and revision history for one company.",
          )}
        </p>
      </div>
      {companyId === null ? (
        <Card>
          <CardHeader>
            <CardTitle>{t("Select a company")}</CardTitle>
            <CardDescription>
              {t("Reporting learning is company-scoped. Choose a company in the sidebar to open its owner dashboard.")}
            </CardDescription>
          </CardHeader>
          <CardContent>
            <p className="text-sm text-muted-foreground">
              {t("No company data is loaded while All companies is selected.")}
            </p>
          </CardContent>
        </Card>
      ) : (
        <ReportingWorkspace key={companyId} companyId={companyId} />
      )}
    </div>
  );
}

function ReportingWorkspace({ companyId }: { companyId: number }) {
  const [tab, setTab] = React.useState("overview");

  return (
    <Tabs value={tab} onValueChange={setTab} className="gap-4">
      <TabsList className="w-full max-w-xl" aria-label={t("Reporting learning sections")}>
        <TabsTrigger value="overview">{t("Overview")}</TabsTrigger>
        <TabsTrigger value="draft">{t("Draft and evaluation")}</TabsTrigger>
        <TabsTrigger value="queue">{t("Review queue")}</TabsTrigger>
      </TabsList>
      <TabsContent value="overview">
        <ReportingOverview companyId={companyId} />
      </TabsContent>
      <TabsContent value="draft">
        <ReportingDraftEvaluation companyId={companyId} />
      </TabsContent>
      <TabsContent value="queue">
        <ReportingReviewQueue companyId={companyId} />
      </TabsContent>
    </Tabs>
  );
}
