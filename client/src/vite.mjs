import { execFile } from "node:child_process";
import path from "node:path";

const TYPEGEN_DEBOUNCE_MS = 100;

function runTypegen(goDir, outPath) {
  return new Promise((resolve, reject) => {
    // Typegen executes the app, so it must build for this machine even when
    // GOOS or GOARCH select a cross-compilation target.
    const env = { ...process.env };
    delete env.GOOS;
    delete env.GOARCH;
    execFile("go", ["run", ".", "-typegen", outPath], { cwd: goDir, env }, (err, _stdout, stderr) => {
      if (err) {
        reject(new Error(`arc typegen failed: ${stderr || err.message}`));
        return;
      }
      resolve();
    });
  });
}

function isWatchedGoFile(file) {
  return file.endsWith(".go") && !file.endsWith("_test.go");
}

/**
 * Vite plugin for github.com/yarlson/arc.
 *
 * Configures Vite's production manifest build, enables CORS for Go dev mode,
 * sends browser visits to the Go server, loads `@yarlson/arc/devtools` in
 * `vite dev` only, and re-runs `go run . -typegen` on
 * startup and when `.go` files change. `arc dev` and `arc build` run typegen
 * themselves and set ARC_SKIP_TYPEGEN=1 so the plugin does not repeat it.
 */
export function arcVite(options = {}) {
  const entry = options.entry ?? "src/main.tsx";
  const outDir = options.outDir ?? "dist";
  const typegenOut = options.typegenOut ?? "src/arc.gen.ts";
  const goOrigin = options.goOrigin ?? process.env.ARC_GO_ORIGIN ?? "http://localhost:8080";
  const skipTypegen = process.env.ARC_SKIP_TYPEGEN === "1";
  const goDir = options.goDir && !skipTypegen ? path.resolve(options.goDir) : "";

  const triggerTypegen = async () => {
    if (!goDir) return;
    const absOut = path.resolve(typegenOut);
    await runTypegen(goDir, absOut);
  };

  const devtools = options.devtools ?? true;
  // Set by `arc dev`: the browser loads everything, Vite modules included, from this origin.
  const publicOrigin = process.env.ARC_PUBLIC_ORIGIN;
  let serving = false;
  let entryID = "";

  return {
    name: "arc-vite",
    config(userConfig, env) {
      serving = env.command === "serve";
      const port = userConfig.server?.port ?? 5173;
      const origin = publicOrigin ?? `http://localhost:${port}`;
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
          // Pages are served by Go, so asset URLs in CSS must point at Vite.
          ...(userConfig.server?.origin ? {} : { origin }),
          ...(publicOrigin ? { hmr: { clientPort: Number(new URL(publicOrigin).port) || 80 } } : {}),
          proxy: {
            "/_arc": goOrigin,
          },
        },
        // The dev tools import is added at serve time; pre-bundle it with the
        // other dependencies so Vite does not reload the page to optimize it.
        ...(serving && devtools ? { optimizeDeps: { include: ["@yarlson/arc/devtools"] } } : {}),
      };
    },
    configResolved(config) {
      entryID = path.resolve(config.root, entry).split(path.sep).join("/");
    },
    transform(code, id) {
      // In dev only, load the dev tools from the entry module. Production
      // builds never see the import, so they contain no dev tools code.
      if (!serving || !devtools || id.split("?")[0] !== entryID) return null;
      return { code: `${code}\nimport "@yarlson/arc/devtools";\n`, map: null };
    },
    async buildStart() {
      await triggerTypegen();
    },
    configureServer(server) {
      server.middlewares.use((req, res, next) => {
        const wantsPage = req.method === "GET" && (req.headers.accept ?? "").includes("text/html");
        if (wantsPage && (req.url === "/" || req.url === "/index.html")) {
          res.statusCode = 302;
          res.setHeader("Location", `${goOrigin}/`);
          res.end();
          return;
        }
        next();
      });

      if (!goDir) return;
      let timer;
      let failed = false;
      const schedule = (file) => {
        if (!isWatchedGoFile(file)) return;
        clearTimeout(timer);
        timer = setTimeout(() => {
          triggerTypegen().then(
            () => {
              // Clear Vite's error overlay after a failed run.
              if (failed) server.ws.send({ type: "full-reload" });
              failed = false;
            },
            (err) => {
              const message = err instanceof Error ? err.message : String(err);
              failed = true;
              server.config.logger.error(`[arc-vite] ${message}`);
              server.ws.send({ type: "error", err: { message, stack: "", plugin: "arc-vite" } });
            }
          );
        }, TYPEGEN_DEBOUNCE_MS);
      };
      server.watcher.add(goDir);
      for (const event of ["change", "add", "unlink"]) {
        server.watcher.on(event, schedule);
      }
    },
  };
}
