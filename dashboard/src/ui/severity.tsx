import { SEVERITIES } from "@/incident";
import type { Severity as Name } from "@/server/api";
import css from "./severity.module.css";

/** How bad an incident is: a word, and strokes like those of the rhythm. No colour says it. */
export function Severity({ of }: { of: Name }) {
  const { word, strokes } = Object.hasOwn(SEVERITIES, of)
    ? SEVERITIES[of]
    : { word: "Not known", strokes: 0 };
  return (
    <span className={css.severity} data-severity={of}>
      <svg viewBox="0 0 20 16" fill="none" stroke="currentColor" aria-hidden="true">
        {[1, 2, 3, 4].map((place) => (
          <rect
            key={place}
            x={place * 5 - 4}
            y={15 - place * 3.5}
            width="3"
            height={place * 3.5}
            fill={place <= strokes ? "currentColor" : "none"}
          />
        ))}
      </svg>
      {word}
    </span>
  );
}
