// The API address. On one origin (docker compose: nginx proxies the API) it is
// empty and paths are relative. When the site and the API are on different
// domains (nabu.<domain> and nabu-api.<domain>), the address comes from
// /config.json of the host.
let apiBase = "";

export function setApiBase(url: string | undefined | null) {
  apiBase = (url ?? "").replace(/\/+$/, "");
}

export function getApiBase(): string {
  return apiBase;
}

// The plugin talks to nabu-core through the plugin gateway: memory routes of
// the old core API are rewritten to /api/v1/plugins/memory/* (FTR.NAB.MEM-0004
// R2). Core routes used by the screen (model connections, conversations) stay
// on the core.
const MEMORY_PREFIXES = [
  "/api/v1/memories",
  "/api/v1/people",
  "/api/v1/comm",
  "/api/v1/commitments",
  "/api/v1/memory-tasks",
  "/api/v1/channels",
  "/admin/api/v1/settings/comm",
  "/admin/api/v1/settings/memory-collect",
  "/admin/api/v1/comm",
];

function isMemoryPath(path: string): boolean {
  return MEMORY_PREFIXES.some((p) => path === p || path.startsWith(`${p}/`) || path.startsWith(`${p}?`));
}

export function gatewayPath(path: string): string {
  if (!isMemoryPath(path)) return path;
  if (path.startsWith("/api/v1/")) return `/api/v1/plugins/memory/${path.slice("/api/v1/".length)}`;
  if (path.startsWith("/admin/api/v1/")) return `/admin/api/v1/plugins/memory/${path.slice("/admin/api/v1/".length)}`;
  return path;
}

/** The full URL of an API path: apiBase + the plugin gateway path. */
export function apiUrl(path: string): string {
  return apiBase + gatewayPath(path);
}

/** Loads /config.json of the site; its absence (dev server, compose) is not an error. */
export async function loadRuntimeConfig(fetchImpl: typeof fetch = fetch): Promise<void> {
  try {
    const res = await fetchImpl("/config.json", { cache: "no-store" });
    if (!res.ok) return;
    const cfg = (await res.json()) as { apiBaseUrl?: string };
    setApiBase(cfg.apiBaseUrl);
  } catch {
    // No file or not JSON: the API is on the same origin.
  }
}
