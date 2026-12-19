import { useEffect, useState } from "react";
import { loadRuntimeConfig } from "./api/base";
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
  const [ready, setReady] = useState(false);
  useEffect(() => {
    void loadRuntimeConfig().finally(() => setReady(true));
  }, []);
  if (!ready) return null;
  return (
    <>
      <style>{".plugin-memory-page::-webkit-scrollbar{display:none}"}</style>
      {admin ? <CommAdmin /> : <MemoryPage />}
    </>
  );
}
