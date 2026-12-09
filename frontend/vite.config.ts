import { defineConfig } from "vite";
import vue from "@vitejs/plugin-vue";

export default defineConfig({
  plugins: [
    vue(),
    {
      name: "keep-dist-placeholder",
      // 保留空目录占位文件，让全新检出的源码也能执行 go test ./...。
      generateBundle() {
        this.emitFile({ type: "asset", fileName: ".gitkeep", source: "" });
      }
    }
  ],
  define: {
    __BUILD_STAMP__: JSON.stringify(new Date().toLocaleString("zh-CN", { hour12: false }))
  },
  build: {
    outDir: "dist",
    emptyOutDir: true,
    target: "es2022"
  }
});
