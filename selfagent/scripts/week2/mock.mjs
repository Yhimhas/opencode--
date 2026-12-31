// Fixed datasets and paths only. --check never dispatches even a mock request.
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { readFile, writeFile } from "node:fs/promises";
import { join, resolve } from "node:path";
import { config, hash, loadCases, root, splits, verifySeal } from "../week1/collect.mjs";
import { mockOCR } from "./mock-ocr.mjs";
import { score, summarize } from "./mock-score.mjs";

const project = resolve(import.meta.dirname, "../..");
const output = join(project, "eval/week2");
const json = async (path) => JSON.parse(await readFile(path, "utf8"));
const digest = (x) => hash(JSON.stringify(x));

export async function inputs(privateSet) {
  if (!privateSet) {
    const items = await json(join(project, "eval/ocr-cases.json"));
    assert.deepEqual(
      items.map((s) => s.id),
      ["normal", "conflict", "reordered", "inline", "missing-paid"]
    );
    return Promise.all(
      items.map(async (s) => ({
        split: "synthetic",
        sample: { ...s, must_review: s.id === "missing-paid" },
        image: await readFile(resolve(project, "eval", s.image)),
        a: mockOCR(s.id),
      }))
    );
  }

  const seal = await verifySeal();
  const baseline = await json(join(output, "ocr.json"));
  assert.equal(seal.version, baseline.dataset);
  assert.deepEqual(await config("receipt-v3"), baseline.config);
  const batch = [];
  for (const split of splits) {
    const items = await loadCases(split);
    assert.equal(items.length, split === "dev" ? 30 : 12);
    for (const sample of items) {
      const raw = await readFile(join(root, "cache-v3", split, sample.id + ".json"));
      const record = baseline[split].cases.find((r) => r.id === sample.id);
      assert.equal(hash(raw), record.response_sha256);
      const { image, config: source, response } = JSON.parse(raw);
      assert.equal(image, sample.sha256);
      assert.deepEqual(source, baseline.config);
      const a = response.failure ? { version: source.version, error: response.failure } : response;
      batch.push({ split, sample, a, image: await readFile(join(root, split, sample.image)) });
    }
  }
  return batch;
}

export function run(batch, cache, { faults = false } = {}) {
  const args = ["run", "./cmd/mockcompare"];
  if (cache) args.push("-replay");
  if (faults) args.push("-faults");
  const input = batch.map(({ sample, a, image }, i) => ({
    id: sample.id,
    a,
    image: image.toString("base64"),
    snapshot: cache?.[i],
  }));
  const p = spawnSync("go", args, {
    cwd: project,
    windowsHide: true,
    encoding: "utf8",
    input: JSON.stringify(input),
    maxBuffer: 16 * 1024 * 1024,
  });
  if (p.status !== 0) throw new Error(p.error?.message || p.stderr || "mock comparison failed");
  const result = JSON.parse(p.stdout);
  assert.deepEqual(
    result.rows.map((r) => r.id),
    input.map((r) => r.id)
  );
  assert.equal(result.config.mode, "mock");
  return result;
}

async function readOptional(path) {
  try {
    return await readFile(path, "utf8");
  } catch (err) {
    if (err.code !== "ENOENT") throw err;
  }
}

async function main() {
  const args = process.argv.slice(2);
  if (
    !["--capture", "--check", "--verify"].includes(args[0]) ||
    args.length > 2 ||
    (args.length === 2 && args[1] !== "--private")
  ) {
    throw new Error("usage: node scripts/week2/mock.mjs --capture|--check|--verify [--private]");
  }
  const [mode, scope] = args;
  const privateSet = scope === "--private";
  const dataset = privateSet ? "csig-v1" : "synthetic";
  const cachePath = join(privateSet ? root : output, "mock-b-v1.json");
  const reportPath = join(output, "mock-" + dataset + ".json");
  const batch = await inputs(privateSet);
  const identity = batch.map(({ sample, a, image }) => [sample.id, hash(image), digest(a)]);
  assert.equal(new Set(identity.map((row) => row[1])).size, batch.length);
  const source = digest(identity);
  let stored = await readOptional(cachePath);
  if (!stored && mode !== "--capture") throw new Error("missing B cache, run --capture first");
  if (stored && mode === "--capture")
    throw new Error("B cache exists, use --check for read-only replay");

  let fresh;
  if (mode !== "--check") fresh = run(batch);
  if (!stored) {
    const data = { source, config: fresh.config, snapshots: fresh.rows.map((r) => r.snapshot) };
    stored = JSON.stringify(data, null, 2) + "\n";
  }
  const cache = JSON.parse(stored);
  assert.equal(cache.source, source, "A or input images changed");
  assert.equal(cache.snapshots.length, batch.length);
  const replay = run(batch, cache.snapshots);
  // D is downstream of the cached extractions. Its version is frozen in the
  // report, separately from the input, B transport and billing snapshots.
  const { rules: captureRules, number_verifier: captureVerifier, ...captured } = cache.config;
  const { rules: currentRules, number_verifier: currentVerifier, ...active } = replay.config;
  assert.ok(currentVerifier && (!captureVerifier || typeof captureVerifier === "string"));
  assert.ok(captureRules === "fixed-d-v2" || captureRules === currentRules);
  assert.deepEqual(captured, active, "mock configuration changed");
  if (fresh) assert.equal(digest(fresh), digest(replay), "capture and replay differ");

  const groups = {};
  for (const [i, row] of replay.rows.entries()) {
    const { sample, split, a } = batch[i];
    const { calls, charged_cents, held_cents, reserved_cents } = row.snapshot;
    assert.ok(calls <= replay.config.plan.max_calls);
    assert.ok(
      charged_cents + held_cents <= reserved_cents &&
        reserved_cents <= replay.config.plan.budget_cents
    );
    if (privateSet) {
      assert.equal(row.snapshot.width, sample.width);
      assert.equal(row.snapshot.height, sample.height);
      assert.equal(
        row.snapshot.b.error,
        "no_fixture",
        "private images must have no scripted prediction"
      );
    }
    const scored = score(sample, a, row);
    assert.ok(!scored.must_review || scored.D.length, "mandatory case released");
    (groups[split] ??= []).push(scored);
  }

  const report = {
    dataset,
    mode: "mock",
    blind_evaluated: false,
    real_model_calls: 0,
    extraction_sha256: digest({ source, config: captured, snapshots: cache.snapshots }),
    config: replay.config,
    splits: {},
  };
  for (const [split, rows] of Object.entries(groups)) {
    const summary = summarize(rows);
    report.splits[split] = { summary, cases: rows };
    console.log(
      split,
      "n",
      rows.length,
      "C released",
      summary.C.released,
      "D released",
      summary.D.released,
      "B errors",
      summary.B.errors,
      "mock calls in first run",
      summary.mock_calls,
      "charged",
      summary.mock_charged_cents
    );
  }
  const prior = await readOptional(reportPath);
  const data = JSON.stringify(report, null, 2) + "\n";
  if (prior !== undefined || mode !== "--capture")
    assert.equal(hash(prior ?? ""), hash(data), "comparison report changed");
  if (mode === "--capture") {
    await writeFile(cachePath, stored, { flag: "wx" });
    if (prior === undefined) await writeFile(reportPath, data, { flag: "wx" });
  }
  console.log("replay OK, replay calls 0, real model calls 0");
}

if (import.meta.main) await main();
