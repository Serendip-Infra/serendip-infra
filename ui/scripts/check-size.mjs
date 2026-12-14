// Fails the build when the console's first load, its gzipped JavaScript,
// exceeds the budget (specs/016-ui-mvp plan.md decision 10). The first load
// is what index.html loads before the first paint: its module script and
// the chunks it preloads. Screens people open rarely load later, in their
// own chunks (RP-164, spec 036 T013); they're listed, and the total is
// printed, but only the first load is held to the budget. Standard library
// only.
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { gzipSync } from "node:zlib";

const BUDGET = 176 * 1024; // spec 030 (RP-164): was 160
const root = new URL("../../cmd/serendipd/console/dist/app/", import.meta.url).pathname.replace(/^\/([A-Za-z]:)/, "$1");
const assets = join(root, "assets");

// What index.html loads at once: <script type="module" src> and <link rel="modulepreload" href>.
const html = readFileSync(join(root, "index.html"), "utf8");
const first = new Set();
for (const m of html.matchAll(/<script\b[^>]*\btype="module"[^>]*\bsrc="\/assets\/([^"]+\.js)"/g)) first.add(m[1]);
for (const m of html.matchAll(/<link\b[^>]*\brel="modulepreload"[^>]*\bhref="\/assets\/([^"]+\.js)"/g)) first.add(m[1]);
if (first.size === 0) {
  console.error("index.html loads no module script: the first load can't be measured");
  process.exit(1);
}

let firstLoad = 0;
let total = 0;
for (const name of readdirSync(assets).sort()) {
  if (!name.endsWith(".js")) continue;
  const size = gzipSync(readFileSync(join(assets, name))).length;
  total += size;
  const now = first.has(name);
  if (now) firstLoad += size;
  console.log(`${name}: ${(size / 1024).toFixed(1)} KiB gz${now ? " (first load)" : " (on demand)"}`);
}
console.log(`first load: ${(firstLoad / 1024).toFixed(1)} KiB gz (budget ${BUDGET / 1024} KiB); all JS: ${(total / 1024).toFixed(1)} KiB gz`);
if (firstLoad > BUDGET) {
  console.error("over budget");
  process.exit(1);
}
