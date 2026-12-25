/** Times in the zone of the person. The browser tells it with a cookie. */

import type { SessionSummary } from "./server/api";

export const ZONE_COOKIE = "pharos_zone";

export function zoneFrom(value: string | undefined): string {
  try {
    return new Intl.DateTimeFormat("en", { timeZone: value ?? "" }).resolvedOptions().timeZone;
  } catch {
    return "UTC";
  }
}

const write = (at: string, zone: string, options: Intl.DateTimeFormatOptions) =>
  new Intl.DateTimeFormat("en-GB", { ...options, timeZone: zone }).format(new Date(at));

export const clock = (at: string, zone: string) =>
  write(at, zone, { hour: "2-digit", minute: "2-digit" });
export const day = (at: string, zone: string) => write(at, zone, { day: "numeric", month: "long" });
export const weekday = (at: string, zone: string) =>
  write(at, zone, { weekday: "long", day: "numeric", month: "long" });
export const exact = (at: string, zone: string) =>
  write(at, zone, { dateStyle: "long", timeStyle: "long" });

/** How long something took, in words. */
export function length(from: string, to: string): string {
  const seconds = Math.max(0, Math.round((Date.parse(to) - Date.parse(from)) / 1000));
  const words = (number: number, one: string) => `${number} ${one}${number === 1 ? "" : "s"}`;
  if (seconds < 60) return words(seconds, "second");
  if (seconds < 3600) return words(Math.round(seconds / 60), "minute");
  const hours = Math.floor(seconds / 3600);
  const minutes = Math.round((seconds % 3600) / 60);
  if (hours >= 24) return words(Math.round(hours / 24), "day");
  return minutes === 0 || minutes === 60
    ? words(hours + (minutes === 60 ? 1 : 0), "hour")
    : `${words(hours, "hour")} and ${words(minutes, "minute")}`;
}

/** A moment close to now, such as "09:15 today" or "09:15 on 28 December". */
export function near(at: string, zone: string, now = Date.now()): string {
  const away = (days: number) => weekday(new Date(now + days * 86_400_000).toISOString(), zone);
  const name = weekday(at, zone);
  const words = name === away(0) ? "today" : name === away(1) ? "tomorrow" : `on ${day(at, zone)}`;
  return `${clock(at, zone)} ${words}`;
}

/** Put the sessions of one day together. They are sorted already. */
export function byDay(sessions: SessionSummary[], zone: string): [string, SessionSummary[]][] {
  const found: [string, SessionSummary[]][] = [];
  for (const one of sessions) {
    const name = weekday(one.last_event_at, zone);
    const last = found.at(-1);
    if (last?.[0] === name) last[1].push(one);
    else found.push([name, [one]]);
  }
  return found;
}

/** The days between two moments, such as "24 December" or "30 November to 2 December". */
export function span(from: string, to: string, zone: string): string {
  const [first, last] = [day(from, zone), day(to, zone)];
  if (first === last) return last;
  const [number, month] = first.split(" ");
  return `${last.endsWith(` ${month}`) ? number : first} to ${last}`;
}
