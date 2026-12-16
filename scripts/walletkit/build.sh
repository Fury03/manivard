#!/usr/bin/env bash
# Builds web/static/vendor/stellar-wallets-kit.js: Stellar Wallets Kit 2.8.0 (MIT,
# https://github.com/Creit-Tech/Stellar-Wallets-Kit) and the parts of its dependencies that
# entry.js uses, as one minified ES module, so the page loads it with a plain
# <script type="module"> and has no build step. Also writes the licences of everything in it.
# Versions are pinned in package.json and package-lock.json. Needs Node 22+.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
out="$here/../../web/static/vendor"
cd "$here"
npm ci --no-audit --no-fund
mkdir -p "$out"
npx esbuild entry.js --bundle --format=esm --platform=browser --target=es2020 --minify \
  --legal-comments=none --define:process.env.NODE_ENV='"production"' \
  --metafile=node_modules/.meta.json --outfile="$out/stellar-wallets-kit.js"
node licenses.mjs node_modules/.meta.json "$out/stellar-wallets-kit.LICENSES.txt" LICENSE-stellar-wallets-kit
sha256sum "$out/stellar-wallets-kit.js"
