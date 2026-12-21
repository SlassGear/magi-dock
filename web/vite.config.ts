/// <reference types="vitest/config" />
import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
export default defineConfig({
  // "./assets/…": the server names them under the path prefix it serves
  // the pages under (internal/workbench/basepath.go basePage).
  base: "./",
  plugins: [react(), tailwindcss()],
  resolve: { alias: { "@": new URL("./src", import.meta.url).pathname } },
  // themes.test.ts reads the stylesheets as text (?raw); Vitest blanks CSS
  // modules it isn't told to load.
  test: { css: { include: [/\/src\/(style|themes)\.css/] } },
});
