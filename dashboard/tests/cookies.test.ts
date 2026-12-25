import { beforeEach, describe, expect, it, vi } from "vitest";
import type { Session } from "@/server/cookies";

const session: Session = {
  company: "ten_01MAH2YAY8G7WRS80YJJNESXWN",
  issuer: "https://login.example.com/acme",
  access: "a".repeat(3000),
  refresh: "r".repeat(2000),
  id: null,
  until: 1_800_000_000,
};

async function load(address = "https://pharos.example.com") {
  vi.resetModules();
  vi.stubEnv("PHAROS_DASHBOARD_KEY", "ab".repeat(32));
  vi.stubEnv("PHAROS_DASHBOARD_CLIENT_SECRET", "cd".repeat(16));
  vi.stubEnv("PHAROS_DASHBOARD_URL", address);
  vi.stubEnv("PHAROS_API_URL", "https://api.example.com");
  return import("@/server/cookies");
}

const jar = (cookies: { name: string; value: string }[]) => (name: string) =>
  cookies.find((one) => one.name === name)?.value;

describe("cookies", () => {
  beforeEach(() => vi.useRealTimers());

  it("come back as they were, in pieces that a browser keeps", async () => {
    const { seal, open } = await load();
    const made = await seal("session", session);
    expect(made.filter((one) => one.value).length).toBeGreaterThan(1);
    for (const one of made) expect(one.name.length + one.value.length).toBeLessThan(4000);
    expect(made.every((one) => (one.seconds === 0) === (one.value === ""))).toBe(true);
    expect(JSON.stringify(made)).not.toContain("aaaaaaaa");
    expect(await open("session", jar(made))).toEqual(session);
  });

  it("are refused when they were changed, are of another kind, or are old", async () => {
    const { seal, open } = await load();
    const made = await seal("session", { ...session, access: "a", refresh: null });
    const [first] = made;
    if (!first) throw new Error("no cookie");
    const flip = first.value.at(-5) === "A" ? "B" : "A";
    const changed = first.value.slice(0, -5) + flip + first.value.slice(-4);
    expect(await open("session", () => undefined)).toBeNull();
    expect(await open("session", jar([{ ...first, value: changed }]))).toBeNull();
    expect(await open("session", jar([{ ...first, value: "x.y.z" }]))).toBeNull();
    const asReason = first.name.replace("session", "reason");
    expect(await open("reason", jar([{ name: asReason, value: first.value }]))).toBeNull();
    vi.useFakeTimers({ now: Date.now() + 13 * 3600 * 1000 });
    expect(await open("session", jar(made))).toBeNull();
  });

  it("belong to one address when there is https", async () => {
    const safe = await load();
    expect((await safe.seal("flow", {} as never))[0]?.name).toBe("__Host-pharos_flow");
    expect(safe.cookieOptions(5)).toMatchObject({ httpOnly: true, secure: true, sameSite: "lax" });
    const here = await load("http://127.0.0.1:47618");
    expect((await here.seal("flow", {} as never))[0]?.name).toBe("pharos_flow");
  });

  it("refuse to be too large", async () => {
    const { seal } = await load();
    await expect(seal("session", { ...session, access: "a".repeat(30_000) })).rejects.toThrow();
    // Node.js takes 16 KB of headers. The ID token is the first thing to go.
    const large = await seal("session", { ...session, id: "i".repeat(7000) });
    expect(large.reduce((sum, one) => sum + one.name.length + one.value.length, 0)).toBeLessThan(
      12_000,
    );
    const { open } = await load();
    expect(await open("session", jar(large))).toEqual({ ...session, id: null });
  });
});

describe("settings", () => {
  it("are checked before anything runs", async () => {
    const { read } = await import("@/server/settings");
    const good = {
      PHAROS_DASHBOARD_KEY: "0".repeat(64),
      PHAROS_DASHBOARD_CLIENT_SECRET: "cd".repeat(16),
      PHAROS_DASHBOARD_URL: "https://pharos.example.com",
      PHAROS_API_URL: "http://api:47615",
    };
    expect(read(good).clientId).toBe("pharos-dashboard");
    for (const change of [
      { PHAROS_DASHBOARD_KEY: "" },
      { PHAROS_DASHBOARD_CLIENT_SECRET: "" },
      { PHAROS_DASHBOARD_CLIENT_SECRET: "short" },
      { PHAROS_DASHBOARD_KEY: "g".repeat(64) },
      { PHAROS_DASHBOARD_URL: "pharos.example.com" },
      { PHAROS_DASHBOARD_URL: "https://pharos.example.com/path" },
      { PHAROS_API_URL: "file:///etc/passwd" },
      { PHAROS_API_URL: undefined },
    ]) {
      expect(() => read({ ...good, ...change }), JSON.stringify(change)).toThrow();
    }
    // The error names the setting and never its value.
    expect(() => read({ ...good, PHAROS_DASHBOARD_KEY: "secret" })).not.toThrow(/secret/);
  });
});
