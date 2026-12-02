import vue from "@vitejs/plugin-vue";
import { defineConfig } from "vite";

// 构建产物直接写入 Go 的 embed 目录，由 internal/web/server.go 以 /assets/ 前缀提供。
export default defineConfig({
  plugins: [vue()],
  base: "/assets/",
  server: {
    proxy: {
      "/api": "http://127.0.0.1:8080",
      "/auth": "http://127.0.0.1:8080",
    },
  },
  build: {
    outDir: "../internal/web/static",
    emptyOutDir: true,
    target: "es2022",
    assetsInlineLimit: 0,
    // 控制台使用严格 CSP（script-src 'self'），不能出现内联脚本。
    modulePreload: { polyfill: false },
    rollupOptions: {
      output: {
        entryFileNames: "chunks/[name]-[hash].js",
        chunkFileNames: "chunks/[name]-[hash].js",
        assetFileNames: "chunks/[name]-[hash][extname]",
      },
    },
  },
});
