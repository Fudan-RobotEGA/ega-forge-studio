import { defineConfig } from "vite";
import vue from "@vitejs/plugin-vue";

export default defineConfig({
  plugins: [vue()],
  cacheDir: "../../../.temp/vite-cache",
  define: {
    __BUILD_STAMP__: JSON.stringify(new Date().toLocaleString("zh-CN", { hour12: false }))
  },
  build: {
    outDir: "../../../.temp/frontend",
    emptyOutDir: true,
    target: "es2022"
  }
});
