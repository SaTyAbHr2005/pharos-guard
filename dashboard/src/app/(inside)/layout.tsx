import type { ReactNode } from "react";
import { getMe } from "@/server/api";
import { Frame } from "@/ui/frame";

export default async function Inside({ children }: { children: ReactNode }) {
  const me = await getMe();
  return <Frame me={me.ok ? me.value : null}>{children}</Frame>;
}
