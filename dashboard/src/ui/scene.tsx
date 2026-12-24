import type { ReactNode } from "react";
import css from "./scene.module.css";

/** Depth lines of a sea chart: rings around the lighthouse that are not quite round. */
function depth(size: number): string {
  const points = Array.from({ length: 49 }, (_, at) => {
    const turn = (at / 48) * 2 * Math.PI;
    const far =
      size *
      (1 +
        0.09 * Math.sin(3 * turn + size / 60) +
        0.05 * Math.sin(5 * turn - size / 45) +
        0.03 * Math.cos(7 * turn + size / 30));
    return [1000 + far * 1.25 * Math.cos(turn), 640 + far * Math.sin(turn)];
  });
  const middle = (a: number[] = [], b: number[] = []) =>
    [0, 1].map((side) => (((a[side] ?? 0) + (b[side] ?? 0)) / 2).toFixed(1)).join(" ");
  const curves = points
    .slice(1)
    .map((point, at) => {
      const corner = point.map((one) => one.toFixed(1)).join(" ");
      return `Q${corner} ${middle(point, points[at + 2] ?? points[1])}`;
    })
    .join("");
  return `M${middle(points[0], points[1])}${curves}`;
}

const LINES = [70, 120, 185, 265, 360, 470, 600, 750, 920, 1120];

/** The chart at night, with a lighthouse that shines or does not. */
export function Scene({ children, light = true }: { children: ReactNode; light?: boolean }) {
  return (
    <div className={css.scene}>
      <div className={css.sea} aria-hidden="true">
        {light && <div className={css.beam} />}
        <svg className={css.chart} viewBox="0 0 1400 900" preserveAspectRatio="xMidYMid slice">
          {LINES.map((size) => (
            <path key={size} d={depth(size)} />
          ))}
          <g className={css.tower}>
            <path d="M992 604h16v12h-16zM989 619h22v20h-22zM984 642h32v22h-32z" />
            {light && <circle cx="1000" cy="610" r="5" />}
          </g>
        </svg>
      </div>
      {children}
    </div>
  );
}
