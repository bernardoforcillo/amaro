import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// In development the Go server proxies to this dev server, so open the Go
// server's address (http://localhost:8080), not Vite's.
export default defineConfig({
  plugins: [react()],
  server: { port: 5173, strictPort: true },
});
