// Diagnostic only. Never create B predictions from a receipt label or OCR output.
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { readFile } from "node:fs/promises";
import { resolve } from "node:path";
import { inputs } from "./mock.mjs";

const args = process.argv.slice(2);
if (args.length && (args.length !== 1 || args[0] !== "--check"))
  throw new Error("usage: node scripts/week2/number.mjs [--check]");
const batch = await inputs(true);
const regions = batch.map(({ sample, a, image }) => ({
  width: sample.width,
  height: sample.height,
  image: image.toString("base64"),
  box: a.fields?.number?.box ?? [0, 0, 0, 0],
}));
const run = spawnSync("go", ["run", "./cmd/numbercheck", "-metadata"], {
  cwd: resolve(import.meta.dirname, "../.."),
  windowsHide: true,
  encoding: "utf8",
  input: JSON.stringify(regions),
});
if (run.status !== 0) throw new Error(run.error?.message || run.stderr || "number check failed");
const { alphabet, rows } = JSON.parse(run.stdout);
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
    unconfirmed_correct: 0,
    correct_mixed: 0,
    supported_correct_mixed: 0,
    wrong_pixel_readings: 0,
  });
  g.total++;
  const raw = a.fields?.number?.raw;
  const truth = sample.fields.number?.raw;
  const mixed = /[A-Za-z]/.test(raw ?? "") && /[0-9]/.test(raw ?? "");
  if (raw && raw === truth) {
    g.correct_ocr++;
    if (mixed) g.correct_mixed++;
    if (digits !== raw) g.unconfirmed_correct++;
  }
  if (digits && digits !== truth) g.wrong_pixel_readings++;
  if (!raw) g.no_number++;
  else if (![...raw].every((c) => alphabet.includes(c))) g.unsupported++;
  else if (!digits) g.unverified++;
  else if (digits !== raw) g.conflict++;
  else if (digits === truth) {
    g.supported_correct++;
    if (mixed) g.supported_correct_mixed++;
  } else g.supported_wrong++;
}
const report = { version: rows[0].version, alphabet, groups };
if (args[0] === "--check") {
  const path = new URL("../../eval/week2/number.json", import.meta.url);
  assert.deepEqual(report, JSON.parse(await readFile(path, "utf8")));
}
console.log(JSON.stringify(report, null, 2));
