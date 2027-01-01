import { execFileSync } from "node:child_process"
import { createMDX } from "fumadocs-mdx/next"
import type { NextConfig } from "next"

// The Docker build has no .git, so the commit is optional.
function docsCommit(): string {
  try {
    return execFileSync("git", ["rev-parse", "--short=12", "HEAD"], {
      encoding: "utf8",
      stdio: ["ignore", "pipe", "ignore"],
    }).trim()
  } catch {
    return ""
  }
}

const config: NextConfig = {
  env: { DOCS_COMMIT: docsCommit() },
  output: "export",
  reactStrictMode: true,
}

const withMDX = createMDX({});

export default withMDX(config);