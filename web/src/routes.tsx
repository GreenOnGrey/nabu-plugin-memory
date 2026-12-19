import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { loadRuntimeConfig } from "./api/base";
import { installPluginMessages } from "./lib/i18n";
import { MemoryPage } from "./pages/Memory";
import { CommAdmin } from "./pages/admin/Comm";

export interface PluginHostContext {
  pluginId: string;
  basePath: string;
  admin: boolean;
  locale: string;
  theme: string;
  user: { id: string; email: string; name: string; isAdmin: boolean };
  navigate: (path: string) => void;
  apiFetch: (path: string, init?: RequestInit) => Promise<Response>;
}

/** FTR.NAB.MEM-0004: the memory section content moved from nabu-web. */
export default function Routes({ admin }: PluginHostContext) {
  const { i18n } = useTranslation();
  const [ready, setReady] = useState(false);
  useEffect(() => {
    installPluginMessages(i18n);
    void loadRuntimeConfig().finally(() => setReady(true));
  }, [i18n]);
  if (!ready) return null;
  return admin ? <CommAdmin /> : <MemoryPage />;
}
