import "server-only";
import { cookies } from "next/headers";
import { ZONE_COOKIE, zoneFrom } from "@/time";

/** The time zone of the person. */
export async function zone(): Promise<string> {
  return zoneFrom((await cookies()).get(ZONE_COOKIE)?.value);
}

type Asked = Record<string, string | string[] | undefined>;

/** One value of the address, when it is there exactly one time. */
export function one(asked: Asked, name: string): string | undefined {
  const value = asked[name];
  return typeof value === "string" && value !== "" ? value : undefined;
}
