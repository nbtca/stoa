import preact from "@preact/preset-vite";
import { defineConfig } from "vite-plus";

export default defineConfig({
  plugins: [preact()],
  server: {
    proxy: {
      "/ws": { target: "ws://127.0.0.1:8080", ws: true },
    },
  },
});
