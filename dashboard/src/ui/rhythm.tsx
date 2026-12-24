"use client";

import { type KeyboardEvent, type PointerEvent, useEffect, useMemo, useRef, useState } from "react";
import type { State } from "@/words";
import css from "./rhythm.module.css";

export interface Stroke {
  state: State;
  words: string;
}

/** How high a stroke stands, of 40. */
const HEIGHTS: Record<State, number> = {
  quiet: 12,
  failed: 12,
  confirmed: 22,
  talk: 30,
  asked: 40,
  stopped: 40,
};
const WIDTH = 6;
const LAYERS: State[] = ["quiet", "failed", "talk", "confirmed", "asked", "stopped"];

/**
 * The rhythm of a session, as each lighthouse has one of its own. It shows where
 * the reader is, and takes them to a step.
 */
export function Rhythm({ strokes }: { strokes: Stroke[] }) {
  const [at, setAt] = useState(0);
  const box = useRef<HTMLDivElement>(null);
  const jumped = useRef(false);
  const last = strokes.length - 1;

  const paths = useMemo(
    () =>
      LAYERS.map((state) => ({
        state,
        path: strokes
          .map((one, place) =>
            one.state === state ? `M${place * WIDTH + WIDTH / 2} 40V${40 - HEIGHTS[state]}` : "",
          )
          .join(""),
      })).filter((one) => one.path),
    [strokes],
  );
  const special = useMemo(
    () => strokes.flatMap((one, place) => (one.state === "stopped" ? [place] : [])),
    [strokes],
  );

  useEffect(() => {
    const steps = [...document.querySelectorAll<HTMLElement>("li[data-from]")];
    let waiting = 0;
    const look = () => {
      waiting = 0;
      if (jumped.current) {
        // This scrolling was the jump itself, and the place is known already.
        jumped.current = false;
        return;
      }
      const line = (box.current?.getBoundingClientRect().bottom ?? 0) + 24;
      // They are in order, so half of them can be left out each time.
      let [low, high] = [0, steps.length - 1];
      while (low < high) {
        const middle = Math.ceil((low + high) / 2);
        if ((steps[middle]?.getBoundingClientRect().top ?? 0) <= line) low = middle;
        else high = middle - 1;
      }
      const end = window.innerHeight + window.scrollY >= document.documentElement.scrollHeight - 2;
      const step = steps[end && window.scrollY > 0 ? steps.length - 1 : low];
      if (step) setAt(Number(step.dataset.from));
    };
    const ask = () => {
      waiting ||= requestAnimationFrame(look);
    };
    window.addEventListener("scroll", ask, { passive: true });
    return () => {
      window.removeEventListener("scroll", ask);
      cancelAnimationFrame(waiting);
    };
  }, []);

  function go(wanted: number) {
    const to = Math.min(last, Math.max(0, wanted));
    const steps = [...document.querySelectorAll<HTMLElement>("li[data-from]")];
    const step = steps.find(
      ({ dataset }) => Number(dataset.from) <= to && to <= Number(dataset.to),
    );
    const before = window.scrollY;
    step?.scrollIntoView({ block: "start" });
    jumped.current = window.scrollY !== before;
    setAt(to);
  }

  function press(event: KeyboardEvent) {
    const ways: Record<string, number> = {
      ArrowRight: at + 1,
      ArrowDown: at + 1,
      ArrowLeft: at - 1,
      ArrowUp: at - 1,
      PageDown: at + 10,
      PageUp: at - 10,
      Home: 0,
      End: last,
    };
    const to = ways[event.key];
    if (to === undefined) return;
    event.preventDefault();
    go(to);
  }

  function point(event: PointerEvent<HTMLDivElement>) {
    if (event.type === "pointermove" && event.buttons !== 1) return;
    const { left, width } = event.currentTarget.getBoundingClientRect();
    go(Math.floor(((event.clientX - left) / width) * strokes.length));
  }

  const next = special.find((place) => place > at) ?? special[0];
  return (
    <div className={css.box} ref={box} data-no-print>
      <div
        className={css.rhythm}
        style={{ maxWidth: strokes.length * 16 }}
        role="slider"
        tabIndex={0}
        aria-label="Place in the story"
        aria-valuemin={1}
        aria-valuemax={strokes.length}
        aria-valuenow={at + 1}
        aria-valuetext={`Step ${at + 1} of ${strokes.length}: ${strokes[at]?.words ?? ""}`}
        onKeyDown={press}
        onPointerDown={point}
        onPointerMove={point}
      >
        <svg
          viewBox={`0 0 ${strokes.length * WIDTH} 40`}
          preserveAspectRatio="none"
          aria-hidden="true"
        >
          {paths.map(({ state, path }) => (
            <path key={state} d={path} data-state={state} vectorEffect="non-scaling-stroke" />
          ))}
        </svg>
        <i
          className={css.beam}
          style={{ transform: `translateX(${((at + 0.5) / strokes.length) * 100}%)` }}
        />
      </div>
      {next !== undefined && (
        <button type="button" className={css.next} onClick={() => go(next)}>
          {special.length === 1 ? "Show what was stopped" : "Next stopped action"}
        </button>
      )}
    </div>
  );
}
