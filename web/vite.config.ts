import { defineConfig } from "vitest/config";
import react from "@vitejs/plugin-react";

// In dev, the Go server (`go run ./cmd/chasm serve`) answers /api on 127.0.0.1:8080.
export default defineConfig({
  plugins: [react()],
  server: {
    host: "127.0.0.1",
    proxy: { "/api": "http://127.0.0.1:8080" },
  },
  test: {
    environment: "jsdom",
    globals: true,
    setupFiles: ["src/setupTests.ts"],
  },
});
