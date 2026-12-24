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

// Control characters except tab and new line, everything of the kind "format"
// (direction, zero width, tags), other line ends, fillers that look empty, half
// letters and private ones.
const HIDDEN =
  /[\p{Cc}\p{Cf}\p{Zl}\p{Zp}\p{Cs}\p{Co}\u115F\u1160\u3164\uFFA0\u2800\u034F\u17B4\u17B5\uFE00-\uFE0F\u{E0100}-\u{E01EF}]/u;
const SEEN = new Set(["\n", "\t"]);

// Joiners belong to emoji and to the writing of some languages, but not to an address.
const JOINERS = new Set(["\u200C", "\u200D"]);
const JOINED =
  /[\p{Extended_Pictographic}\p{Emoji_Modifier}\uFE0F\p{Script=Arabic}\p{Script=Devanagari}\p{Script=Bengali}\p{Script=Gurmukhi}\p{Script=Gujarati}\p{Script=Oriya}\p{Script=Tamil}\p{Script=Telugu}\p{Script=Kannada}\p{Script=Malayalam}\p{Script=Sinhala}]/u;
const EMOJI = /\p{Extended_Pictographic}/u;

export function pieces(text: string): Piece[] {
  const found: Piece[] = [];
  let plain = "";
  let before = "";
  for (const letter of text.replaceAll("\r\n", "\n")) {
    const belongs =
      (JOINERS.has(letter) && JOINED.test(before)) || (letter === "\uFE0F" && EMOJI.test(before));
    before = letter;
    if (SEEN.has(letter) || belongs || !HIDDEN.test(letter)) {
      plain += letter;
      continue;
    }
    if (plain) found.push({ text: plain, hidden: false });
    plain = "";
    found.push({ text: codeOf(letter), hidden: true });
  }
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
