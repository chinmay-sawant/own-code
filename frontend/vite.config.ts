import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

// Relative base so the build works at a domain root and under a sub-path.
export default defineConfig({ base: "./", plugins: [react()] });
