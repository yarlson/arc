import { execFile } from "node:child_process";
import path from "node:path";

function runTypegen(goDir, outPath) {
  return new Promise((resolve, reject) => {
    execFile("go", ["run", ".", "-typegen", outPath], { cwd: goDir }, (err, _stdout, stderr) => {
      if (err) {
        reject(new Error(`arc typegen failed: ${stderr || err.message}`));
        return;
      }
      resolve();
    });
  });
}

/**
 * Vite plugin for github.com/yarlson/arc.
 *
 * Configures Vite's production manifest build, enables CORS for Go dev mode,
 * and re-runs `go run . -typegen` automatically on startup and `.go` file saves.
 */
export function arcVite(options = {}) {
  const entry = options.entry ?? "src/main.tsx";
  const outDir = options.outDir ?? "dist";
  const typegenOut = options.typegenOut ?? "src/arc.gen.ts";
  const goOrigin = options.goOrigin ?? "http://localhost:8080";
  const goDir = options.goDir ? path.resolve(options.goDir) : "";

  const triggerTypegen = async () => {
    if (!goDir) return;
    const absOut = path.resolve(typegenOut);
    await runTypegen(goDir, absOut);
  };

  return {
    name: "arc-vite",
    config() {
      return {
        build: {
          manifest: true,
          outDir,
          rollupOptions: {
            input: entry,
          },
        },
        server: {
          cors: true,
          proxy: {
            "/_arc": goOrigin,
          },
        },
      };
    },
    async buildStart() {
      await triggerTypegen();
    },
    configureServer(server) {
      if (!goDir) return;
      server.watcher.add(goDir);
      server.watcher.on("change", (file) => {
        if (file.endsWith(".go")) {
          void triggerTypegen().catch((err) => {
            console.error("[arc-vite]", err instanceof Error ? err.message : err);
          });
        }
      });
    },
  };
}
