import { afterEach, describe, expect, test } from "bun:test";
import { arcVite } from "./vite";

type ServerConfig = {
  cors?: unknown;
  origin?: string;
  proxy?: Record<string, string>;
  hmr?: { clientPort?: number };
};

function configFor(command: "serve" | "build", options = {}) {
  const plugin = arcVite({ goOrigin: "http://localhost:8080", ...options });
  return plugin.config({}, { command }) as { base?: string; server: ServerConfig };
}

afterEach(() => {
  delete process.env.ARC_PUBLIC_ORIGIN;
});

describe("arcVite", () => {
  test("standalone dev lets only the Go origin read Vite responses", () => {
    const config = configFor("serve");
    expect(config.server.cors).toEqual({ origin: "http://localhost:8080" });
    expect(config.server.proxy).toEqual({ "/_arc": "http://localhost:8080" });
    expect(config.base).toBeUndefined();
  });

  test("under arc dev, Vite serves same-origin under its own base without CORS or proxy", () => {
    process.env.ARC_PUBLIC_ORIGIN = "http://localhost:8080";
    const config = configFor("serve");
    expect(config.base).toBe("/_arc/vite/");
    expect(config.server.cors).toBe(false);
    expect(config.server.proxy).toBeUndefined();
    expect(config.server.origin).toBeUndefined();
    expect(config.server.hmr).toEqual({ clientPort: 8080 });
  });

  test("production builds keep the default base", () => {
    process.env.ARC_PUBLIC_ORIGIN = "http://localhost:8080";
    expect(configFor("build").base).toBeUndefined();
  });
});
