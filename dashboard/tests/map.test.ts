import { describe, expect, it } from "vitest";
import { draw, mapSentence, picture, placeName } from "@/map";
import type { DataPlace } from "@/server/api";

const place = (more: Partial<DataPlace> = {}): DataPlace => ({
  agent: "claude_code",
  place: "files.example.net",
  labels: ["confidential"],
  sent: 1,
  stopped: 0,
  last_at: "2026-12-24T09:15:00Z",
  ...more,
});
const agent = (name: string, ...labels: string[]) => ({
  agent: name,
  sessions: 5,
  labels: labels.map((label) => ({ label, sessions: 2 })),
});

describe("the sentence of the data map", () => {
  const say = (places: DataPlace[], more_places = 0, own = false) =>
    mapSentence({ places, more_places }, own, 30);

  it("counts each place once, whoever sent something there", () => {
    expect(
      say([place(), place({ agent: "codex", stopped: 2 }), place({ place: null, sent: 2 })]),
    ).toBe(
      "Agents sent data to 2 places in the last 30 days. Something was stopped on the way to 1.",
    );
  });
  it("says when nothing went anywhere, and when nothing arrived", () => {
    expect(say([], 0, true)).toBe("Your agents sent nothing outside in the last 30 days.");
    expect(say([place({ sent: 0, stopped: 3 })])).toBe(
      "Agents wanted to send data to 1 place in the last 30 days. None is recorded as sent.",
    );
    expect(say([place()])).toBe(
      "Agents sent data to 1 place in the last 30 days. No stop is recorded.",
    );
  });
  it("does not hide that there are more", () => {
    expect(say([place()], 12)).toContain("at least 1 place");
  });
  it("has words for a place that is not a domain", () => {
    expect(placeName(null)).toBe("A place that Pharos could not see");
    expect(placeName("package")).toBe("Something that is not a web address");
    expect(placeName("files.example.net")).toBe("files.example.net");
  });
});

describe("the picture", () => {
  it("has a line for each fact, and none for a number of 0", () => {
    const shown = picture({
      agents: [agent("codex"), agent("claude_code", "confidential", "secret")],
      places: [place({ stopped: 3 }), place({ place: null, sent: 0, stopped: 1 })],
    });
    expect(shown).toMatchObject({
      kinds: ["Confidential data", "Passwords or keys"],
      agents: ["Claude Code"], // Codex touched nothing and sent nothing
      places: ["files.example.net", "A place that Pharos could not see"],
    });
    expect(shown?.went).toEqual([
      { from: 0, to: 0, stopped: false, number: 1 },
      { from: 0, to: 0, stopped: true, number: 3 },
      { from: 0, to: 1, stopped: true, number: 1 },
    ]);
  });

  it("is not there when it would be empty", () => {
    expect(picture({ agents: [], places: [] })).toBeNull();
    expect(picture({ agents: [agent("codex")], places: [] })).toBeNull();
  });

  it("puts what does not fit into one entry, and loses no number", () => {
    const places = Array.from({ length: 200 }, (_, at) => place({ place: `${at}.example.com` }));
    const agents = Array.from({ length: 11 }, (_, at) => agent(`agent_${at}`, `label_${at}`));
    const shown = picture({ agents, places });
    expect(shown?.places).toHaveLength(8);
    expect(shown?.places.at(-1)).toBe("193 more places");
    expect(shown?.agents.at(-1)).toBe("5 more agents");
    expect(shown?.kinds).toHaveLength(6);
    expect(shown?.went.reduce((sum, line) => sum + line.number, 0)).toBe(200);
    expect(shown?.touched.reduce((sum, line) => sum + line.number, 0)).toBe(22);
  });

  it("lets a stopped line end in a bar before the place", () => {
    const [sent, stopped] = draw(
      [
        { from: 0, to: 1, number: 100, stopped: false },
        { from: 0, to: 1, number: 1, stopped: true },
      ],
      1,
      2,
    );
    expect(sent).toMatchObject({ width: 12, bar: null });
    expect(sent?.path).toMatch(/ 100 [\d.]+$/);
    expect(stopped?.width).toBe(2);
    const { x, top, bottom } = stopped?.bar ?? { x: 100, top: 0, bottom: 0 };
    expect(x).toBeGreaterThan(50);
    expect(x).toBeLessThan(90);
    expect(top).toBeLessThan(bottom);
    // They do not lie on each other.
    expect(sent?.path.split("C")[0]).not.toBe(stopped?.path.split("C")[0]);
  });
});
