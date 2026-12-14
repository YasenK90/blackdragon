import { t } from "@/i18n";

import packageJson from "../../package.json";

const currentYear = new Date().getFullYear();

export const APP_CONFIG = {
  name: "BlackDragon",
  version: packageJson.version,
  copyright: `© ${currentYear}, BlackDragon.`,
  meta: {
    title: t("BlackDragon — Autonomous Penetration Testing Console"),
    description: t("Console for the LLM-driven autonomous penetration testing system"),
  },
};
