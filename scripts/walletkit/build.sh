#!/usr/bin/env bash
# Builds web/static/vendor/stellar-wallets-kit.js: Stellar Wallets Kit 2.8.0 (MIT,
# https://github.com/Creit-Tech/Stellar-Wallets-Kit) and the parts of its dependencies that
# entry.js uses, as one minified ES module, so the page loads it with a plain
# <script type="module"> and has no build step. Also writes the licences of everything in it.
# Also builds stellar-wallets-kit-lobstr.js, LOBSTR's module alone (GPL-3.0, see entry-lobstr.js).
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
# LOBSTR separately: its signer library is GPL-3.0 (see entry-lobstr.js).
npx esbuild entry-lobstr.js --bundle --format=esm --platform=browser --target=es2020 --minify \
  --legal-comments=none --metafile=node_modules/.meta-lobstr.json --outfile="$out/stellar-wallets-kit-lobstr.js"
node licenses.mjs node_modules/.meta-lobstr.json "$out/stellar-wallets-kit-lobstr.LICENSES.txt" \
  LICENSE-stellar-wallets-kit stellar-wallets-kit-lobstr.js
sha256sum "$out/stellar-wallets-kit.js" "$out/stellar-wallets-kit-lobstr.js"
