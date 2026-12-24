import type { NextConfig } from "next";

const here = import.meta.dirname;

const config: NextConfig = {
  turbopack: { root: here },
  outputFileTracingRoot: here,
  // One small folder with everything, only for the image
  output: process.env.PHAROS_IMAGE ? "standalone" : undefined,
  poweredByHeader: false,
  // For the files that src/proxy.ts leaves out. It sets stricter ones for the pages.
  headers: async () => [
    {
      source: "/:file(_next/static/.*|icon\\.svg)",
      headers: [
        { key: "Content-Security-Policy", value: "default-src 'none'; frame-ancestors 'none'" },
        { key: "X-Content-Type-Options", value: "nosniff" },
        { key: "Referrer-Policy", value: "same-origin" },
      ],
    },
  ],
  reactStrictMode: true,
  // Nobody outside needs to know how the pages are built.
  productionBrowserSourceMaps: false,
  devIndicators: false,
};

export default config;
