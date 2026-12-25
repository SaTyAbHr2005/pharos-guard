/**
 * Text that an agent, a web page or an attacker may have written.
 *
 * React shows it as text and never as a page. What is left are letters that
 * nobody can see or that turn the text around, so that an address looks like
 * another one. They become visible here.
 */

export interface Piece {
  text: string;
  /** The name of a hidden letter, such as U+202E */
  hidden: boolean;
}

/** Say whether a text holds letters that nobody can see. */
export const hasHidden = (text: string): boolean => pieces(text).some((one) => one.hidden);

/** Bring the reason for something serious into one line, and say what is wrong with it. */
export function readReason(typed: string): { text: string; problem: string | null } {
  const text = typed.trim().replace(/\s+/g, " ");
  const letters = [...text].length;
  const problem = hasHidden(text)
    ? "The reason holds letters that nobody can see. Type it again."
    : letters < 10 || letters > 300
      ? "Write 10 to 300 letters."
      : null;
  return { text, problem };
}

/** The first letters of a text. An emoji is never cut in half. */
export function start(text: string, letters: number): string {
  let found = "";
  let number = 0;
  for (const letter of text) {
    if (number++ === letters) break;
    found += letter;
  }
  return found;
}

/** The beginning and the end of a very long text, such as a path. */
export function short(text: string, first = 200, last = 60): string {
  const letters = [...text];
  if (letters.length <= first + last + 10) return text;
  return `${letters.slice(0, first).join("")} … ${letters.slice(-last).join("")}`;
}

// Control characters except tab and new line, everything that Unicode calls ignorable
// or a format (direction, zero width, fillers, tags), other line ends, half letters,
// private ones, ones without a meaning, and an empty Braille letter.
const HIDDEN =
  /[\p{Cc}\p{Cf}\p{Default_Ignorable_Code_Point}\p{Zl}\p{Zp}\p{Cs}\p{Co}\p{Cn}\u2800]/u;
const SEEN = new Set(["\n", "\t"]);

// Joiners belong to emoji and to the writing of some languages, but not to an address.
const JOINERS = new Set(["\u200C", "\u200D"]);
const JOINED =
  /[\p{Extended_Pictographic}\p{Emoji_Modifier}\uFE0F\p{Script=Arabic}\p{Script=Devanagari}\p{Script=Bengali}\p{Script=Gurmukhi}\p{Script=Gujarati}\p{Script=Oriya}\p{Script=Tamil}\p{Script=Telugu}\p{Script=Kannada}\p{Script=Malayalam}\p{Script=Sinhala}]/u;
const EMOJI = /\p{Extended_Pictographic}/u;

/** So many signs stand out in one text. Later ones are plain text, in brackets. */
const MOST_SIGNS = 20;

export function pieces(text: string): Piece[] {
  const found: Piece[] = [];
  let plain = "";
  let before = "";
  let signs = 0;
  // Hidden letters in a row are one sign. Otherwise somebody could make a page of
  // some thousand letters so large that nobody can open it.
  let row: string[] = [];
  const endRow = () => {
    const [first] = row;
    if (!first) return;
    const same = row.every((one) => one === first);
    const more = row.length === 1 ? "" : same ? ` ×${row.length}` : ` and ${row.length - 1} more`;
    if (signs++ < MOST_SIGNS) {
      if (plain) found.push({ text: plain, hidden: false });
      plain = "";
      found.push({ text: first + more, hidden: true });
    } else plain += `[${first}${more}]`;
    row = [];
  };
  for (const letter of text.replaceAll("\r\n", "\n")) {
    const belongs =
      (JOINERS.has(letter) && JOINED.test(before)) || (letter === "\uFE0F" && EMOJI.test(before));
    before = letter;
    if (SEEN.has(letter) || belongs || !HIDDEN.test(letter)) {
      endRow();
      plain += letter;
    } else row.push(codeOf(letter));
  }
  endRow();
  if (plain) found.push({ text: plain, hidden: false });
  return found;
}

/** The same for places that take only text, such as the name of a page. */
export function plain(text: string): string {
  return pieces(text)
    .map((one) => (one.hidden ? `[${one.text}]` : one.text))
    .join("");
}

function codeOf(letter: string): string {
  const code = letter.codePointAt(0) ?? 0;
  return `U+${code.toString(16).toUpperCase().padStart(4, "0")}`;
}
