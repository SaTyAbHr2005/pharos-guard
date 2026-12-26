/** Let a copy of data through, and break the connection when its end is missing. */

const TAIL = 200; // bytes. The last line is much shorter

/**
 * The last line of a complete file is {"type":"end","complete":true}. Without it the
 * stream ends with an error, and the browser says that the download failed. Nothing is
 * kept but the last bytes.
 */
export function onlyComplete(): TransformStream<Uint8Array, Uint8Array> {
  let tail = new Uint8Array(0);
  return new TransformStream({
    transform(piece, out) {
      const end = piece.subarray(-TAIL);
      const both = new Uint8Array(tail.length + end.length);
      both.set(tail);
      both.set(end, tail.length);
      tail = both.slice(-TAIL);
      out.enqueue(piece);
    },
    flush() {
      if (!isEnd(new TextDecoder().decode(tail))) throw new Error("the copy is not complete");
    },
  });
}

function isEnd(tail: string): boolean {
  const last = /(?:^|\n)([^\n]+)\n?$/.exec(tail)?.[1];
  try {
    const line = JSON.parse(last ?? "");
    return line?.type === "end" && line.complete === true;
  } catch {
    return false;
  }
}
