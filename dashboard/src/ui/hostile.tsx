import { pieces } from "@/text";

/** Text that anybody may have written. Hidden letters are shown, and nothing is a link. */
export function Hostile({ children }: { children: string }) {
  return (
    <bdi>
      {pieces(children).map((piece, at) =>
        piece.hidden ? (
          // biome-ignore lint/suspicious/noArrayIndexKey: the pieces never move
          <span key={at} className="hidden-letter" title="A letter that cannot be seen">
            {piece.text}
          </span>
        ) : (
          piece.text
        ),
      )}
    </bdi>
  );
}
