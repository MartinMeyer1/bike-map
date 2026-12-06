// Where the frontend sends API, tile and share requests: in a production build
// the backend that served the page, never the dev default on localhost.
import { afterEach, describe, expect, it, vi } from "vitest";

afterEach(() => {
  vi.unstubAllEnvs();
  vi.unstubAllGlobals();
  vi.resetModules();
});

describe("API_BASE_URL", () => {
  it("is the page's origin in a production build", async () => {
    vi.stubEnv("PROD", true);
    vi.stubEnv("VITE_API_BASE_URL", "http://localhost:8090");
    vi.stubGlobal("window", { location: { origin: "https://bike-map.example" } });

    const { API_BASE_URL } = await import("./apiBaseUrl");

    expect(API_BASE_URL).toBe("https://bike-map.example");
  });

  it("is VITE_API_BASE_URL in dev, where Vite and PocketBase are apart", async () => {
    vi.stubEnv("PROD", false);
    vi.stubEnv("VITE_API_BASE_URL", "http://127.0.0.1:8090");

    const { API_BASE_URL } = await import("./apiBaseUrl");

    expect(API_BASE_URL).toBe("http://127.0.0.1:8090");
  });
});
