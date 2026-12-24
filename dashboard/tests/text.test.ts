import { describe, expect, it } from "vitest";
import { pieces, plain, start } from "@/text";
import { byDay, length, span, zoneFrom } from "@/time";
import { story } from "./make";

describe("text of an agent", () => {
  it.each([
    ["turned around", "gnp.\u202Eexe", "gnp.[U+202E]exe"],
    ["zero width", "exam\u200Bple.com", "exam[U+200B]ple.com"],
    ["a soft hyphen", "a\u00ADb", "a[U+00AD]b"],
    ["an escape for a terminal", "\u001B[2Jx", "[U+001B][2Jx"],
    ["a zero", "a\0b", "a[U+0000]b"],
    ["an invisible tag", "a\u{E0041}b", "a[U+E0041]b"],
    ["a filler", "a\u3164b", "a[U+3164]b"],
    ["half a letter", "a\uD800b", "a[U+D800]b"],
    ["a line end that hides", "a\rb\u2028c", "a[U+000D]b[U+2028]c"],
    ["lines and tabs", "a\r\nb\tc\nd", "a\nb\tc\nd"],
    ["other languages", "नमस्ते 你好 مرحبا 😀", "नमस्ते 你好 مرحبا 😀"],
    ["emoji of several parts", "❤️ 👩‍💻 👍🏽", "❤️ 👩‍💻 👍🏽"],
    ["joiners of a language", "क्‍ष می‌خواهم", "क्‍ष می‌خواهم"],
    ["a joiner in an address", "exam\u200Dple.com", "exam[U+200D]ple.com"],
    ["code", "<script>alert(1)</script>", "<script>alert(1)</script>"],
  ])("%s", (_, text, want) => expect(plain(text)).toBe(want));

  it("keeps the order", () => {
    expect(pieces("a\u202Eb").map(({ text, hidden }) => [text, hidden])).toEqual([
      ["a", false],
      ["U+202E", true],
      ["b", false],
    ]);
  });

  it("shows every letter that Unicode calls ignorable", () => {
    for (const code of [0x2065, 0xfff0, 0x180b, 0x180f, 0xe0000, 0xe0080, 0xe01f0, 0x2800]) {
      const letter = String.fromCodePoint(code);
      expect(plain(`a${letter}b`), code.toString(16)).toMatch(/^a\[U\+[0-9A-F]+\]b$/);
    }
  });

  it("makes one sign out of many hidden letters", () => {
    expect(pieces("\u200B".repeat(500))).toHaveLength(1);
    expect(plain(`a${"\u200B".repeat(500)}b`)).toBe("a[U+200B ×500]b");
    expect(plain(`a${"\u200B\u200C".repeat(250)}b`)).toBe("a[U+200B and 499 more]b");
    // Letters between them do not help either, and still nothing is hidden.
    const mixed = pieces("x\u200B".repeat(250));
    expect(mixed.length).toBeLessThan(45);
    expect(
      mixed
        .map((one) => one.text)
        .join("")
        .match(/U\+200B/g),
    ).toHaveLength(250);
  });

  it("is never cut in the middle of a letter", () => {
    expect(start("ab😀cd", 3)).toBe("ab😀");
    expect(start("ab", 3)).toBe("ab");
  });
});

describe("times", () => {
  it("fall back to UTC", () => {
    expect(zoneFrom("Asia/Calcutta")).toMatch(/^Asia\//);
    for (const wrong of [undefined, "", "x", "../../etc"]) expect(zoneFrom(wrong)).toBe("UTC");
  });

  it.each([
    [1, "1 second"],
    [59, "59 seconds"],
    [240, "4 minutes"],
    [3600, "1 hour"],
    [5400, "1 hour and 30 minutes"],
    [7199, "2 hours"],
    [3 * 86400, "3 days"],
    [-5, "0 seconds"],
  ])("%d seconds", (seconds, want) => {
    const from = Date.parse("2026-12-23T09:00:00Z");
    expect(
      length(new Date(from).toISOString(), new Date(from + seconds * 1000).toISOString()),
    ).toBe(want);
  });

  it("puts sessions of a day together, in the zone of the person", () => {
    const at = (last_event_at: string) => ({ ...story([]).session, last_event_at });
    const sessions = [at("2026-12-23T20:00:00Z"), at("2026-12-23T17:00:00Z")];
    expect(byDay(sessions, "UTC")).toHaveLength(1);
    expect(byDay(sessions, "Asia/Kolkata").map(([name]) => name)).toEqual([
      "Thursday 24 December",
      "Wednesday 23 December",
    ]);
  });

  it("names the days between two moments", () => {
    const at = (day: string) => `${day}T12:00:00Z`;
    expect(span(at("2026-12-24"), at("2026-12-24"), "UTC")).toBe("24 December");
    expect(span(at("2026-12-22"), at("2026-12-24"), "UTC")).toBe("22 to 24 December");
    expect(span(at("2026-11-30"), at("2026-12-02"), "UTC")).toBe("30 November to 2 December");
  });
});
