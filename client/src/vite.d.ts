export interface ArcViteOptions {
  /** Path to the Go package directory that supports `-typegen <path>` (e.g. ".."). */
  goDir?: string;
  /** Output file path for generated TypeScript definitions (default: "src/arc.gen.ts"). */
  typegenOut?: string;
  /** Client entry module for Vite production manifest builds (default: "src/main.tsx"). */
  entry?: string;
  /** Output directory for Vite production build (default: "dist"). */
  outDir?: string;
  /** Go server origin for dev proxy (default: "http://localhost:8080"). */
  goOrigin?: string;
}

export function arcVite(options?: ArcViteOptions): {
  name: string;
  config?: (config: Record<string, unknown>, env: { command: string }) => Record<string, unknown>;
  buildStart?: () => Promise<void> | void;
  configureServer?: (server: {
    watcher: {
      add: (paths: string | string[]) => void;
      on: (event: string, cb: (file: string) => void) => void;
    };
  }) => void;
};
