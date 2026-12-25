import { describe, expect, it } from "vitest";
import { apiUrl, gatewayPath, loadRuntimeConfig, setApiBase } from "./base";

describe("gatewayPath", () => {
  it("rewrites memory user routes through the plugin gateway", () => {
    expect(gatewayPath("/api/v1/comm/notes?limit=100")).toBe("/api/v1/plugins/memory/comm/notes?limit=100");
    expect(gatewayPath("/api/v1/people?q=anna")).toBe("/api/v1/plugins/memory/people?q=anna");
    expect(gatewayPath("/api/v1/people/123/merge")).toBe("/api/v1/plugins/memory/people/123/merge");
    expect(gatewayPath("/api/v1/memories/123")).toBe("/api/v1/plugins/memory/memories/123");
    expect(gatewayPath("/api/v1/memory-tasks/collect")).toBe("/api/v1/plugins/memory/memory-tasks/collect");
    expect(gatewayPath("/api/v1/channels")).toBe("/api/v1/plugins/memory/channels");
  });

  it("rewrites memory admin routes through the plugin gateway", () => {
    expect(gatewayPath("/admin/api/v1/settings/comm")).toBe("/admin/api/v1/plugins/memory/settings/comm");
    expect(gatewayPath("/admin/api/v1/settings/memory-collect")).toBe("/admin/api/v1/plugins/memory/settings/memory-collect");
    expect(gatewayPath("/admin/api/v1/comm/usage?month=2026-12")).toBe("/admin/api/v1/plugins/memory/comm/usage?month=2026-12");
  });

  it("keeps core routes used by the memory screen on the core", () => {
    expect(gatewayPath("/admin/api/v1/model-connections")).toBe("/admin/api/v1/model-connections");
    expect(gatewayPath("/api/v1/conversations?archived=false")).toBe("/api/v1/conversations?archived=false");
    expect(gatewayPath("/api/v1/config")).toBe("/api/v1/config");
  });
});

describe("apiUrl", () => {
  it("uses the api base from config.json and applies the gateway rewrite", async () => {
    setApiBase("");
    await loadRuntimeConfig(async () => new Response(JSON.stringify({ apiBaseUrl: "https://nabu-api.example.org/" }), { status: 200 }));
    expect(apiUrl("/admin/api/v1/comm/usage?month=2026-12")).toBe("https://nabu-api.example.org/admin/api/v1/plugins/memory/comm/usage?month=2026-12");
    expect(apiUrl("/admin/api/v1/model-connections")).toBe("https://nabu-api.example.org/admin/api/v1/model-connections");
    setApiBase("");
  });

  it("stays relative without config.json", async () => {
    setApiBase("");
    await loadRuntimeConfig(async () => new Response("", { status: 404 }));
    expect(apiUrl("/api/v1/comm/notes")).toBe("/api/v1/plugins/memory/comm/notes");
  });
});
