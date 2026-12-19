// The plugin talks to nabu-core through the plugin gateway: memory routes of
// the old core API are rewritten to /api/v1/plugins/memory/* (FTR.NAB.MEM-0004
// R2). Core routes used by the screen (model connections, conversations) stay
// on the core.
const MEMORY_PREFIXES = [
  "/api/v1/memories",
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

export function apiUrl(path: string): string {
  return gatewayPath(path);
}

export async function loadRuntimeConfig(): Promise<void> {}
