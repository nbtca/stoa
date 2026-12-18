// Fails when the gzipped web client grows past its budget, so growth is a decision someone
// makes on purpose. Run after `vp run web#build`.
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { gzipSync } from "node:zlib";

const dir = "apps/web/dist/assets";
const budgets = [
  { ext: ".js", limit: 30_000 },
  { ext: ".css", limit: 8000 },
];

const files = readdirSync(dir);
let over = false;
for (const { ext, limit } of budgets) {
  let size = 0;
  for (const name of files.filter((n) => n.endsWith(ext))) {
    size += gzipSync(readFileSync(join(dir, name)), { level: 9 }).length;
  }
  const line = `${ext.slice(1)}: ${(size / 1000).toFixed(2)} kB gzipped, budget ${limit / 1000} kB`;
  if (size > limit) {
    over = true;
    process.stderr.write(`over budget: ${line}\n`);
  } else {
    process.stdout.write(`${line}\n`);
  }
}
process.exitCode = over ? 1 : 0;
