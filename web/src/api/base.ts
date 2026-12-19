// The plugin talks to nabu-core through the plugin gateway: the old core routes
// are rewritten to /api/v1/plugins/memory/* (FTR.NAB.MEM-0004 R2).
function gateway(path: string): string {
  if (path.startsWith("/api/v1/")) return "/api/v1/plugins/memory/" + path.slice("/api/v1/".length);
  if (path.startsWith("/admin/api/v1/")) return "/admin/api/v1/plugins/memory/" + path.slice("/admin/api/v1/".length);
  return path;
}
export function apiUrl(path: string): string {
  return gateway(path);
}
export async function loadRuntimeConfig(): Promise<void> {}
