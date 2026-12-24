import type { Metadata, Viewport } from "next";
import localFont from "next/font/local";
import { connection } from "next/server";
import type { ReactNode } from "react";
import { Look } from "@/ui/astryx";
import "./globals.css";

// Files of @fontsource-variable, with the SIL Open Font License 1.1

const title = localFont({
  src: "../../node_modules/@fontsource-variable/archivo/files/archivo-latin-wdth-normal.woff2",
  variable: "--font-title",
  weight: "100 900",
  declarations: [{ prop: "font-stretch", value: "62% 125%" }],
  display: "swap",
});
const text = localFont({
  src: "../../node_modules/@fontsource-variable/atkinson-hyperlegible-next/files/atkinson-hyperlegible-next-latin-wght-normal.woff2",
  variable: "--font-text",
  weight: "200 800",
  display: "swap",
});
const code = localFont({
  src: "../../node_modules/@fontsource-variable/atkinson-hyperlegible-mono/files/atkinson-hyperlegible-mono-latin-wght-normal.woff2",
  variable: "--font-code",
  weight: "200 800",
  display: "swap",
  preload: false,
});

export const metadata: Metadata = {
  title: { default: "Pharos", template: "%s · Pharos" },
  description: "What people asked their agents, what the agents did, and what was stopped.",
  robots: { index: false, follow: false },
};

export const viewport: Viewport = {
  themeColor: [
    { media: "(prefers-color-scheme: light)", color: "#f3f7f9" },
    { media: "(prefers-color-scheme: dark)", color: "#08151d" },
  ],
};

export default async function Layout({ children }: { children: ReactNode }) {
  await connection(); // every page is made for one request, because it needs its nonce
  return (
    <html lang="en" className={`${title.variable} ${text.variable} ${code.variable}`}>
      <body>
        <Look>{children}</Look>
      </body>
    </html>
  );
}
