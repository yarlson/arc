export interface ArcViteOptions {
  /** Path to the Go package directory that supports `-typegen <path>` (e.g. ".."). */
  goDir?: string;
  /** Output file path for generated TypeScript definitions (default: "src/arc.gen.ts"). */
  typegenOut?: string;
  /** Client entry module for Vite production manifest builds (default: "src/main.tsx"). */
  entry?: string;
  /** Output directory for Vite production build (default: "dist"). */
  outDir?: string;
  /** Go server origin for the dev proxy and the browser redirect (default: $ARC_GO_ORIGIN or "http://localhost:8080"). */
  goOrigin?: string;
  /** Load the arc dev tools and error overlay in `vite dev` (default: true). Production builds never include them. */
  devtools?: boolean;
}

/** A Vite plugin. Vite calls the hooks; application code does not. */
export function arcVite(options?: ArcViteOptions): {
  name: string;
  config(config: unknown, env: unknown): Record<string, unknown>;
  configResolved(config: unknown): void;
  transform(code: string, id: string): { code: string; map: null } | null;
  buildStart(): Promise<void>;
  configureServer(server: unknown): void;
};
