import nkzw from "@nkzw/oxlint-config/vite-plus";
import { defineConfig } from "vite-plus";

export default defineConfig({
  staged: {
    "*.{ts,tsx,js,json,css,md,yaml}": "vp check --fix",
  },
  fmt: {},
  lint: {
    extends: [nkzw],
    env: nkzw.env ?? {},
    ignorePatterns: ["**/dist/**"],
    jsPlugins: [{ name: "vite-plus", specifier: "vite-plus/oxlint-plugin" }],
    rules: { "vite-plus/prefer-vite-plus-imports": "error" },
    options: { typeAware: true, typeCheck: true },
  },
  run: {
    cache: true,
    tasks: {
      "build:server": {
        command:
          'go build -trimpath -ldflags="-s -X main.version=$(git describe --always --dirty)" -o bin/stoa ./cmd/stoa',
        cache: false,
      },
      size: {
        command: "vpx scripts/size.ts",
        dependsOn: ["web#build"],
        cache: false,
      },
      e2e: {
        command: "vpx e2e/meeting.ts",
        dependsOn: ["build:server", "web#build"],
        cache: false,
      },
    },
  },
});
