// Diagnostic only. Never create B predictions from a receipt label or OCR output.
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { resolve } from "node:path";
import { inputs } from "./mock.mjs";

const batch = await inputs(true);
const regions = batch.map(({ sample, a, image }) => ({
  width: sample.width,
  height: sample.height,
  image: image.toString("base64"),
  box: a.fields?.number?.box ?? [0, 0, 0, 0],
}));
const run = spawnSync("go", ["run", "./cmd/numbercheck"], {
  cwd: resolve(import.meta.dirname, "../.."),
  windowsHide: true,
  encoding: "utf8",
  input: JSON.stringify(regions),
});
if (run.status !== 0) throw new Error(run.error?.message || run.stderr || "number check failed");
const rows = JSON.parse(run.stdout);
assert.equal(rows.length, batch.length);

const groups = {};
for (const [i, { sample, a, split }] of batch.entries()) {
  const { digits, version } = rows[i];
  assert.equal(version, rows[0].version);
  const g = (groups[split] ??= {
    total: 0,
    no_number: 0,
    unsupported: 0,
    unverified: 0,
    conflict: 0,
    supported_correct: 0,
    supported_wrong: 0,
    correct_ocr: 0,
  });
  g.total++;
  const raw = a.fields?.number?.raw;
  const truth = sample.fields.number?.raw;
  if (raw && raw === truth) g.correct_ocr++;
  if (!raw) g.no_number++;
  else if (!/^[0-9]+$/.test(raw)) g.unsupported++;
  else if (!digits) g.unverified++;
  else if (digits !== raw) g.conflict++;
  else if (digits === truth) g.supported_correct++;
  else g.supported_wrong++;
}
console.log(JSON.stringify({ version: rows[0].version, groups }, null, 2));
