import { loadConfigFromFile, mergeConfig } from "vite";

const loaded = await loadConfigFromFile({ command: "serve", mode: "development" }, "vite.config.ts", process.cwd());

export default mergeConfig(loaded.config, {
  server: { host: "0.0.0.0", port: 5173, strictPort: true, allowedHosts: true },
  plugins: [
    {
      name: "o18-walk-session",
      configureServer(server) {
        server.middlewares.use("/api/v1/auth/session", (_req, res) => {
          res.setHeader("content-type", "application/json");
          res.end(JSON.stringify({ username: "nas-admin" }));
        });
      }
    }
  ]
});
