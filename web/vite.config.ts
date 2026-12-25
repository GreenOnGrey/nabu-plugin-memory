import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import { federation } from "@module-federation/vite";

export default defineConfig({
  // Static files are served under the plugin path of the host (FTR.NAB.PLG-0001).
  base: "/plugins/memory/ui/",
  plugins: [
    react(),
    federation({
      name: "nabu_plugin_memory",
      filename: "remoteEntry.js",
      exposes: { "./routes": "./src/routes.tsx" },
      shared: {
        react: { singleton: true, strictVersion: false },
        "react-dom": { singleton: true, strictVersion: false },
        "react/jsx-runtime": { singleton: true, strictVersion: false },
        "react-router-dom": { singleton: true, strictVersion: false },
        "@tanstack/react-query": { singleton: true, strictVersion: false },
        i18next: { singleton: true, strictVersion: false },
        "react-i18next": { singleton: true, strictVersion: false },
        "@green-on-grey/ui-kit": { singleton: true, requiredVersion: "^1.46.0" },
      },
      manifest: false,
      dts: false,
    }),
  ],
  build: { outDir: "dist" },
});
