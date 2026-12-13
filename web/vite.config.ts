import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import path from "node:path";

const target = process.env.ESTEIRA_DEV_TARGET || "http://127.0.0.1:4580";

export default defineConfig({
  plugins: [react()],
  build: {
    outDir: path.resolve(__dirname, "../internal/webui/dist"),
    emptyOutDir: true,
    sourcemap: false,
  },
  server: {
    port: 5181,
    fs: { allow: [path.resolve(__dirname, "..")] },
    proxy: Object.fromEntries(["/v1", "/git", "/dl", "/healthz", "/.well-known"].map((p) => [p, { target, changeOrigin: false }])),
  },
});
