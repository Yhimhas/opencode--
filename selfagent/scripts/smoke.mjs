// Runs against an already started local API. Uses only synthetic fixtures.
import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { readFile } from "node:fs/promises";
import { setTimeout as delay } from "node:timers/promises";

const token = process.env.API_TOKEN;
assert.ok(token, "set API_TOKEN to match the running API");
const root = "http://127.0.0.1:8080/jobs";
const auth = { Authorization: "Bearer " + token };
const normal = await readFile(new URL("../testdata/normal.png", import.meta.url));
const conflict = await readFile(new URL("../testdata/conflict.png", import.meta.url));

async function request(url, options = {}, expected = 200) {
  const response = await fetch(url, { headers: auth, signal: AbortSignal.timeout(15000), ...options });
  assert.equal(response.status, expected, url);
  return response;
}
async function submit(key, image, status = 202, mime = "image/png") {
  return (await request(root, {
    method: "POST",
    headers: { ...auth, "Idempotency-Key": key, "Content-Type": mime },
    body: image,
  }, status)).json();
}
async function waitForDecision(id) {
  for (let i = 0; i < 105; i++) {
    const job = await (await request(root + "/" + id)).json();
    if (!["pending", "processing"].includes(job.status)) return job;
    await delay(200);
  }
  throw Error("timed out waiting for decision");
}

const health = await (await request("http://127.0.0.1:8080/healthz", {headers:{}})).json();
assert.equal(health.vlm_offline, true);
assert.ok(["fixture","mock"].includes(health.vlm));
if (process.env.VLM_MODE) assert.equal(health.vlm, process.env.VLM_MODE);
await request(root, { method: "POST", headers: {} }, 401);
await submit(randomUUID(), Buffer.from("not a png"), 415);
const key = randomUUID();
const accepted = await submit(key, normal);
const good = await waitForDecision(accepted.id);
assert.equal(good.status, "completed");
assert.match(good.state.vlm.version, health.vlm === "mock" ? /^mock-chat-v1\/glm\// : /^fixture-vlm-v1$/);
assert.match(good.state.ocr.version, /^rapidocr-/);
for (const field of Object.values(good.state.ocr.fields)) {
  const { lines } = good.state.ocr;
  const line = lines[field.line_index];
  assert.ok(line.text.includes(field.raw) && lines[field.label_line_index].text.includes(field.label));
  assert.equal(line.quad.length, 4);
  assert.ok(field.confidence >= 0 && field.confidence <= 1 && field.confidence !== null);
  assert.equal(field.detection_box.length, 4);
}
assert.deepEqual(good.state.result, { number: "000123", date: "2026-12-20", paid_cents: 13800 });
const repeated = await submit(key, normal);
assert.equal(repeated.id, good.id);
if (health.vlm === "mock") {
  const bill = good.state.mock_billing;
  assert.equal(bill.status, "settled");
  assert.equal(bill.calls, 1);
  assert.equal(bill.held_cents, 0);
  assert.ok(bill.charged_cents > 0 && bill.charged_cents <= bill.reserved_cents);
  assert.equal(bill.available_cents + bill.charged_cents, bill.budget_cents);
  assert.deepEqual(repeated.state.mock_billing, bill);
  console.log("PASS  mock reservation, settlement and idempotent replay");
} else {
  assert.equal(good.state.mock_billing, undefined);
}
await submit(key, conflict, 409);
console.log("PASS  normal receipt, authentication, image validation and idempotency");

const review = await waitForDecision((await submit(randomUUID(), conflict)).id);
assert.equal(review.status, "waiting_review");
assert.ok(review.state.assessment.reasons.includes("paid.disagreement"));
assert.ok(!review.state.result);
const url = root + "/" + review.id;
assert.deepEqual(Buffer.from(await (await request(url + "/image")).arrayBuffer()), conflict);
const correct = (version, expected) => request(url + "/review", {
  method: "POST",
  headers: { ...auth, "Content-Type": "application/json" },
  body: JSON.stringify({
    version, action: "correct", reason: "已核对实付行",
    values: { number: "000124", date: "2026-12-20", paid_cents: 13800 },
  }),
}, expected);
await correct(review.version - 1, 409);
const final = await (await correct(review.version, 200)).json();
assert.equal(final.state.result.paid_cents, 13800);
assert.equal(final.state.assessment.candidate.paid_cents, 18800);
await correct(review.version, 409);
const events = await (await request(url + "/events")).text();
assert.match(events, /"status":"completed"/);
assert.ok(!events.includes("000124") && !events.includes("paid_cents"));
console.log("PASS  conflict, evidence, stale and repeated reviews, correction and SSE");

// These files have no VLM fixture. Check that OCR still reads the pixels independently.
for (const [name, number, paid] of [
  ["reordered.jpg", "00087152", "237.80"], ["inline.png", "0015067", "76.00"],
  ["missing-paid.png", "000932", undefined],
]) {
  const bytes = await readFile(new URL("../testdata/ocr/" + name, import.meta.url));
  const mime = name.endsWith(".jpg") ? "image/jpeg" : "image/png";
  const job = await waitForDecision((await submit(randomUUID(), bytes, 202, mime)).id);
  assert.equal(job.status, "waiting_review");
  assert.equal(job.state.vlm.error, "no_fixture");
  assert.ok(!job.state.assessment.candidate);
  const { fields } = job.state.ocr;
  assert.equal(fields.number.raw, number);
  assert.equal(fields.paid?.raw, paid);
  const reasons = job.state.assessment.reasons;
  assert.ok(!reasons.includes("invalid_ocr_line"));
  for (const key of Object.keys(fields)) assert.ok(!reasons.includes(key + ".invalid_source"));
  if (name === "inline.png") {
    assert.equal(fields.paid.line_index, fields.paid.label_line_index);
    assert.ok(fields.paid.box[2] < job.state.ocr.lines[fields.paid.line_index].box[2]);
  }
}
console.log("PASS  real OCR on unseen layouts, inline character boxes and missing payment");
