import type { NextConfig } from "next";

const here = import.meta.dirname;

const config: NextConfig = {
  turbopack: { root: here },
  outputFileTracingRoot: here,
  // One small folder with everything, only for the image
  output: process.env.PHAROS_IMAGE ? "standalone" : undefined,
  poweredByHeader: false,
  reactStrictMode: true,
  // Nobody outside needs to know how the pages are built.
  productionBrowserSourceMaps: false,
  devIndicators: false,
};

export default config;
