import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

export default defineConfig({
  plugins: [react()],
  // The Go binary embeds this directory. public/.gitkeep keeps it present in
  // a checkout that has not built the UI.
  build: { outDir: "../internal/ui/dist", emptyOutDir: true },
  server: { proxy: { "/api": "http://127.0.0.1:8080" } },
});
