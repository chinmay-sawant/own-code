import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

// Same setup as ../ownframe/frontend: a project GitHub Pages site gets the
// repo-name base, and the build writes to the repo-root docs/ folder (one
// directory behind frontend/), which GitHub Pages publishes. The written
// guides live in ../documentation/ so the build can own docs/.
export default defineConfig({
  base: "/own-code/",
  plugins: [react()],
  build: {
    outDir: "../docs",
    emptyOutDir: true,
  },
  // The site reads files outside the frontend folder in development.
  server: { fs: { allow: [".."] } },
});
