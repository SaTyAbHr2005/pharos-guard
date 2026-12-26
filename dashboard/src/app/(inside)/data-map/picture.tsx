import { draw, type Line, type Picture as Shown } from "@/map";
import { Hostile } from "@/ui/hostile";
import css from "./page.module.css";

/**
 * Three columns with lines between them. It is only for the eyes: the lists of the page
 * say the same in words, so a screen reader does not get it.
 */
export function Picture({ shown }: { shown: Shown }) {
  const { kinds, agents, places, touched, went } = shown;
  const rows = Math.max(kinds.length, agents.length, places.length);
  return (
    <div className={css.picture} aria-hidden="true">
      <div className={css.heads}>
        <p>What they touched</p>
        <p>Agents</p>
        <p>Where data went</p>
      </div>
      <div className={css.flows} style={{ height: `${rows * 4.25}rem` }}>
        <Column names={kinds} />
        <Gap lines={touched} left={kinds.length} right={agents.length} />
        <Column names={agents} />
        <Gap lines={went} left={agents.length} right={places.length} sending />
        <Column names={places} />
      </div>
      <p className={css.key}>
        <span>
          <i data-of="touched" /> touched
        </span>
        <span>
          <i data-of="sent" /> sent
        </span>
        <span>
          <i data-of="stopped" /> stopped on the way
        </span>
      </p>
    </div>
  );
}

const Column = ({ names }: { names: string[] }) => (
  <div className={css.column}>
    {names.map((name) => (
      <p key={name}>
        <span>
          <Hostile>{name}</Hostile>
        </span>
      </p>
    ))}
  </div>
);

function Gap(given: { lines: Line[]; left: number; right: number; sending?: boolean }) {
  const { lines, left, right, sending } = given;
  return (
    <svg viewBox="0 0 100 100" preserveAspectRatio="none" className={css.gap}>
      {draw(lines, left, right).map(({ path, width, bar }) => (
        <g key={path} data-of={bar ? "stopped" : sending ? "sent" : "touched"}>
          <path d={path} strokeWidth={width} />
          {bar && <path d={`M${bar.x} ${bar.top}V${bar.bottom}`} strokeWidth="3" />}
        </g>
      ))}
    </svg>
  );
}
