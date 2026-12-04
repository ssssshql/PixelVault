import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// Wails loads the built files from frontend/dist through the Go embed FS, so the
// base must be relative and the output must not be hashed into subdirectories
// the embed pattern would miss.
export default defineConfig({
  plugins: [react()],
  base: "./",
  build: {
    outDir: "dist",
    emptyOutDir: true,
    assetsDir: "assets",
    target: "chrome110",
  },
  server: {
    port: 5173,
    strictPort: true,
  },
});
