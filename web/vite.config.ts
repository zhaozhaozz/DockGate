import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// Dev server proxies API and MCP calls to a locally running dockgate binary.
export default defineConfig({
  plugins: [react()],
  server: {
    port: 5173,
    proxy: {
      "/api": { target: process.env.DOCKGATE_DEV_API ?? "http://127.0.0.1:8080", changeOrigin: true },
      "/mcp": { target: process.env.DOCKGATE_DEV_API ?? "http://127.0.0.1:8080", changeOrigin: true },
    },
  },
  build: { outDir: "dist", emptyOutDir: true, sourcemap: false },
});
