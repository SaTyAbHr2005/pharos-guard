/** Turn the data map into sentences and into a picture of three columns. */

import type { DataMap } from "./server/api";
import { agentName, count, labelName } from "./words";

/** Where data went. It can be a name that anybody has made up. */
export function placeName(place: string | null): string {
  if (place === null) return "A place that Pharos could not see";
  return place === "package" ? "Something that is not a web address" : place;
}

type Rows = Pick<DataMap, "places" | "more_places">;

/** How many places got data, and at how many something was stopped. */
export function mapSentence({ places, more_places }: Rows, own: boolean, days: number): string {
  const agents = own ? "Your agents" : "Agents";
  const time = `in the last ${days} days`;
  const number = (what: "sent" | "stopped") =>
    new Set(places.filter((one) => one[what] > 0).map((one) => one.place)).size;
  const [sent, stopped] = [number("sent"), number("stopped")];
  const least = more_places > 0 ? "at least " : "";
  if (sent === 0 && stopped === 0) {
    return `${agents} sent nothing outside ${time}.`;
  }
  const to = (places: number) => `${least}${count(places, "place")}`;
  if (sent === 0)
    return `${agents} wanted to send data to ${to(stopped)} ${time}. None is recorded as sent.`;
  const first = `${agents} sent data to ${to(sent)} ${time}.`;
  if (stopped === 0) return `${first} No stop is recorded.`;
  return `${first} Something was stopped on the way to ${least}${stopped.toLocaleString("en")}.`;
}

export interface Line {
  /** Rows, counted from 0 */
  from: number;
  to: number;
  number: number;
  stopped: boolean;
}

export interface Picture {
  kinds: string[];
  agents: string[];
  places: string[];
  touched: Line[];
  went: Line[];
}

/** The names of a column. Those that do not fit are together in the last one. */
function column(ids: string[], most: number, name: (id: string) => string, others: string) {
  const all = [...new Set(ids)];
  const shown = all.length > most ? all.slice(0, most - 1) : all;
  const names = shown.map(name);
  if (all.length > most) names.push(`${all.length - shown.length} ${others}`);
  const rows = new Map(all.map((id, at) => [id, Math.min(at, names.length - 1)]));
  return { names, rowOf: (id: string) => rows.get(id) ?? 0 };
}

function add(lines: Line[], from: number, to: number, stopped: boolean, number: number) {
  if (number <= 0) return;
  const same = lines.find((one) => one.from === from && one.to === to && one.stopped === stopped);
  if (same) same.number += number;
  else lines.push({ from, to, stopped, number });
}

const NOWHERE = ""; // no domain has this name

/** What the picture shows, or nothing when no line would be in it. */
export function picture({ agents, places }: Pick<DataMap, "agents" | "places">): Picture | null {
  const kinds = column(
    agents.flatMap((one) => one.labels.map((label) => label.label)),
    6,
    labelName,
    "more kinds",
  );
  const busy = [
    ...places.map((one) => one.agent),
    ...agents.filter((one) => one.labels.length > 0).map((one) => one.agent),
  ];
  // In the order of the list below the picture.
  const ordered = [...agents.map((one) => one.agent).filter((id) => busy.includes(id)), ...busy];
  const middle = column(ordered, 8, agentName, "more agents");
  const ends = column(
    places.map((one) => one.place ?? NOWHERE),
    8,
    (id) => placeName(id === NOWHERE ? null : id),
    "more places",
  );
  const [touched, went]: [Line[], Line[]] = [[], []];
  for (const { agent, labels } of agents) {
    for (const { label, sessions } of labels) {
      add(touched, kinds.rowOf(label), middle.rowOf(agent), false, sessions);
    }
  }
  for (const { agent, place, sent, stopped } of places) {
    const [from, to] = [middle.rowOf(agent), ends.rowOf(place ?? NOWHERE)];
    add(went, from, to, false, sent);
    add(went, from, to, true, stopped);
  }
  if (touched.length + went.length === 0) return null;
  return { kinds: kinds.names, agents: middle.names, places: ends.names, touched, went };
}

export interface Drawn {
  path: string;
  /** In pixels */
  width: number;
  /** Where a stopped line ends: x, and the two ends of the bar */
  bar: { x: number; top: number; bottom: number } | null;
}

const ENDS_AT = 0.72; // of the way. A stopped line never arrives

/** The lines of one gap between two columns, in a square of 100 by 100. */
export function draw(lines: Line[], left: number, right: number): Drawn[] {
  const most = Math.max(1, ...lines.map((line) => line.number));
  const [high, higher] = [100 / Math.max(1, left), 100 / Math.max(1, right)];
  const row = Math.min(high, higher);
  return lines.map((line) => {
    // Sent and stopped between the same two are beside each other.
    const pair = lines.some(
      (one) => one.from === line.from && one.to === line.to && one.stopped !== line.stopped,
    );
    const aside = pair ? row * (line.stopped ? 0.14 : -0.14) : 0;
    const start = (line.from + 0.5) * high + aside;
    const end = (line.to + 0.5) * higher + aside;
    const width = Math.round(Math.max(2, (12 * line.number) / most));
    if (!line.stopped) {
      return { path: `M0 ${n(start)}C50 ${n(start)} 50 ${n(end)} 100 ${n(end)}`, width, bar: null };
    }
    // The first part of the same curve
    const t = ENDS_AT;
    const mix = (a: number, b: number) => a + (b - a) * t;
    const cut = (a: number, b: number, c: number, d: number) => {
      const [ab, bc, cd] = [mix(a, b), mix(b, c), mix(c, d)];
      const [abc, bcd] = [mix(ab, bc), mix(bc, cd)];
      return [ab, abc, mix(abc, bcd)] as const;
    };
    const [x1, x2, x] = cut(0, 50, 50, 100);
    const [y1, y2, y] = cut(start, start, end, end);
    return {
      path: `M0 ${n(start)}C${n(x1)} ${n(y1)} ${n(x2)} ${n(y2)} ${n(x)} ${n(y)}`,
      width,
      bar: { x: n(x), top: n(y - row * 0.2), bottom: n(y + row * 0.2) },
    };
  });
}
const n = (number: number) => Math.round(number * 100) / 100;
