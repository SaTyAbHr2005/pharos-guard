import { exact, near } from "@/time";

/** A moment, with the exact time on hover. Without one there is nothing. */
export function When({ at, zoneName }: { at: string | null | undefined; zoneName: string }) {
  if (!at || Number.isNaN(Date.parse(at))) return "a time that is not known";
  return (
    <time dateTime={at} title={exact(at, zoneName)}>
      {near(at, zoneName)}
    </time>
  );
}
