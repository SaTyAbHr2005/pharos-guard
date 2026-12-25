import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Session } from "@/server/cookies";

const refresh = vi.fn();
vi.mock("openid-client", async (original) => ({
  ...(await original<typeof import("openid-client")>()),
  discovery: vi.fn(async () => ({ serverMetadata: () => ({}) })),
  refreshTokenGrant: (...args: unknown[]) => refresh(...args),
}));

const session: Session = {
  company: "ten_01MAH2YAY8G7WRS80YJJNESXWN",
  issuer: "https://login.example.com/acme",
  access: "old",
  refresh: "first",
  id: "id",
  until: 0,
};

async function load() {
  vi.resetModules();
  vi.stubEnv("PHAROS_DASHBOARD_KEY", "ab".repeat(32));
  vi.stubEnv("PHAROS_DASHBOARD_CLIENT_SECRET", "cd".repeat(16));
  vi.stubEnv("PHAROS_DASHBOARD_URL", "https://pharos.example.com");
  vi.stubEnv("PHAROS_API_URL", "https://api.example.com");
  return import("@/server/login");
}

beforeEach(() => refresh.mockReset());
afterEach(() => vi.unstubAllGlobals());

describe("a new token", () => {
  it("is fetched one time for many pages, and keeps what did not change", async () => {
    const { renew } = await load();
    refresh.mockResolvedValue({ access_token: "new", expiresIn: () => 300 });
    const found = await Promise.all(Array.from({ length: 20 }, () => renew(session)));
    expect(refresh).toHaveBeenCalledTimes(1);
    expect(new Set(found.map((one) => one?.access))).toEqual(new Set(["new"]));
    expect(found[0]).toMatchObject({ refresh: "first", id: "id", company: session.company });
    expect(await renew(session)).toBe(found[0]); // a page that comes a moment later
  });

  it("is told apart from a login service that is away", async () => {
    const { renew, LoginAway } = await load();
    const { ResponseBodyError } = await import("openid-client");
    refresh.mockRejectedValueOnce(
      Object.assign(Object.create(ResponseBodyError.prototype), { error: "invalid_grant" }),
    );
    expect(await renew(session)).toBeNull();
    refresh.mockRejectedValueOnce(new Error("no connection"));
    await expect(renew({ ...session, refresh: "second" })).rejects.toBeInstanceOf(LoginAway);
    refresh.mockResolvedValueOnce({ access_token: "new", expiresIn: () => 300 });
    expect((await renew({ ...session, refresh: "second" }))?.access).toBe("new"); // it tries again
    expect(await renew({ ...session, refresh: null })).toBeNull();
  });
});

describe("addresses", () => {
  it("after a sign-in stay on this website", async () => {
    const { safeNext } = await load();
    expect(safeNext("/sessions?stopped=true#x")).toBe("/sessions?stopped=true");
    for (const wrong of [
      null,
      "",
      "sessions",
      "//evil.example.com",
      "/\\evil.example.com",
      "/\t/evil.example.com",
      "https://evil.example.com",
      "javascript:alert(1)",
      "/.//evil.example.com/x",
      "/..//evil.example.com",
      "/%2e//evil.example.com",
      "/a/..//evil.example.com",
    ]) {
      expect(safeNext(wrong), String(wrong)).toBe("/");
    }
  });

  it("of a company are only asked with a right ID", async () => {
    const { begin, NoSuchCompany, LoginAway } = await load();
    const ask = vi.fn(async () => new Response(null, { status: 404 }));
    vi.stubGlobal("fetch", ask);
    for (const wrong of ["", "ten_", "../admin", "ten_01MAH2YAY8G7WRS80YJJNESXWN/x"]) {
      await expect(begin(wrong, "/"), wrong).rejects.toBeInstanceOf(NoSuchCompany);
    }
    expect(ask).not.toHaveBeenCalled();
    await expect(begin(session.company, "/")).rejects.toBeInstanceOf(NoSuchCompany);
    ask.mockRejectedValueOnce(new Error("no connection"));
    await expect(begin(session.company, "/")).rejects.toBeInstanceOf(LoginAway);
  });
});
