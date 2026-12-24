/** The settings of the dashboard. All of them come from the environment. */

export interface Settings {
  /** Where the browser finds the dashboard, such as https://pharos.example.com */
  address: string;
  /** Where the dashboard finds the API of Pharos */
  api: string;
  /** Encrypts the cookies */
  key: Uint8Array;
  /** The name of the dashboard at the login service of each company */
  clientId: string;
}

let known: Settings | undefined;

export function settings(): Settings {
  known ??= read(process.env);
  return known;
}

export function read(values: Record<string, string | undefined>): Settings {
  const key = values.PHAROS_DASHBOARD_KEY ?? "";
  if (!/^[0-9a-f]{64}$/.test(key)) {
    throw new Error("PHAROS_DASHBOARD_KEY needs 64 hexadecimal digits (32 random bytes)");
  }
  return {
    address: origin("PHAROS_DASHBOARD_URL", values.PHAROS_DASHBOARD_URL),
    api: origin("PHAROS_API_URL", values.PHAROS_API_URL),
    key: Uint8Array.from(Buffer.from(key, "hex")),
    clientId: values.PHAROS_DASHBOARD_CLIENT_ID || "pharos-dashboard",
  };
}

function origin(name: string, value = ""): string {
  const found = URL.canParse(value) ? new URL(value) : undefined;
  if (!found || !/^https?:$/.test(found.protocol) || found.href !== `${found.origin}/`) {
    throw new Error(`${name} needs an address without a path, such as https://pharos.example.com`);
  }
  return found.origin;
}

/** Say whether an address may be used without https. */
export function isHere(address: URL): boolean {
  return ["127.0.0.1", "localhost", "[::1]"].includes(address.hostname);
}
