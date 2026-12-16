// Writes the licence text of every npm package esbuild put into the bundle, read from
// the metafile, so the vendored file ships with the notices its licences require.
import { readFileSync, readdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";

const [meta, out, kitLicense] = process.argv.slice(2);
const inputs = Object.values(JSON.parse(readFileSync(meta, "utf8")).outputs)[0].inputs;
const pkgs = new Set();
for (const f of Object.keys(inputs)) {
  const m = f.match(/node_modules\/((@[^/]+\/)?[^/]+)/);
  if (m) pkgs.add(m[1]);
}
const bundle = process.argv[5] || "stellar-wallets-kit.js";
let text = `Third-party code in ${bundle}, built by scripts/walletkit/build.sh.\n`;
for (const p of [...pkgs].sort()) {
  const dir = join("node_modules", p);
  const pj = JSON.parse(readFileSync(join(dir, "package.json"), "utf8"));
  const file = readdirSync(dir).find((f) => /^(licen[cs]e|copying)/i.test(f));
  let body = file ? readFileSync(join(dir, file), "utf8") : null;
  // The kit's npm package ships no licence file; use the one in its repository.
  if (!body && p === "@creit.tech/stellar-wallets-kit") body = readFileSync(kitLicense, "utf8");
  // A package that declares a standard licence in package.json but ships no file: the
  // standard text, with a note saying where the licence is declared.
  const standard = { "Apache-2.0": "licenses/Apache-2.0.txt", "GPL-3.0": "licenses/GPL-3.0.txt" };
  if (!body && standard[pj.license]) {
    body = `${p} declares "${pj.license}" in its package.json and ships no licence file. ` +
      `The standard ${pj.license} text follows.\n\n` + readFileSync(standard[pj.license], "utf8");
  }
  if (!body) throw new Error(`${p}: no licence file; check its licence before bundling it`);
  text += `\n${"=".repeat(78)}\n${p} ${pj.version} (${pj.license})\n${"=".repeat(78)}\n\n${body.trim()}\n`;
}
writeFileSync(out, text);
console.log(`${pkgs.size} packages: ${[...pkgs].sort().join(", ")}`);
