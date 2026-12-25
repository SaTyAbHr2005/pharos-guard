import type { Part } from "@/story";
import { Hostile } from "./hostile";
import css from "./sentence.module.css";

/** The large sentence at the top of a page, with what matters marked. */
export const Sentence = ({ parts }: { parts: Part[] }) => (
  <h1 className={css.sentence}>
    {parts.map(({ text, mark }) =>
      mark ? (
        <mark key={text} data-state={mark}>
          <Hostile>{text}</Hostile>
        </mark>
      ) : (
        <Hostile key={text}>{text}</Hostile>
      ),
    )}
  </h1>
);
