import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import { execSync } from "node:child_process";
import { readFileSync } from "node:fs";

function appVersion(): string {
  if (process.env.APP_VERSION) return process.env.APP_VERSION;
  const pkg = JSON.parse(readFileSync(new URL("./package.json", import.meta.url), "utf8"));
  try {
    const sha = execSync("git rev-parse --short HEAD", { stdio: ["ignore", "pipe", "ignore"] })
      .toString()
      .trim();
    if (sha) return `${pkg.version}-${sha}`;
  } catch {
    // No git repo in Docker build context.
  }
  return `${pkg.version}-${Date.now().toString(36)}`;
}

const version = appVersion().replace(/[^A-Za-z0-9._-]/g, "-");
const readable = (name: string, ext: string) => `assets/${version}/${name.toLowerCase()}${ext}`;

export default defineConfig({
  plugins: [react()],
  build: {
    rollupOptions: {
      output: {
        entryFileNames: (c) => readable(c.name, ".js"),
        chunkFileNames: (c) => readable(c.name, ".js"),
        assetFileNames: (a) => {
          const n = a.names?.[0] ?? "asset";
          const m = n.match(/^(.*?)(\.[^.]+)?$/)!;
          return readable(m[1].split("/").pop()!, m[2] ?? "");
        },
      },
    },
  },
  server: {
    proxy: {
      "/api": { target: "http://localhost:8080", changeOrigin: true },
      "/auth": { target: "http://localhost:8080", changeOrigin: true },
      "/mcp": { target: "http://localhost:8080", changeOrigin: true },
      "/version": { target: "http://localhost:8080", changeOrigin: true },
    },
  },
});
