import { Empty } from "@green-on-grey/ui-kit";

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

/** FTR.NAB.MEM-0004: the memory UI is moved here from nabu-web; this route is the transition shell. */
export default function Routes({ admin }: PluginHostContext) {
  return <main style={{ padding: 24 }}><Empty icon="brain" title={admin ? "Memory administration" : "Memory"} /></main>;
}
