// Adversarial variants of one public image, never counted as new receipts.
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";
import { mockOCR } from "./mock-ocr.mjs";
import { score, summarize } from "./mock-score.mjs";
import { run } from "./mock.mjs";

const ids = [
  "timeout",
  "invalid-json",
  "trailing-json",
  "empty-paid",
  "missing-date",
  "missing-number",
  "missing-paid",
  "missing-box",
  "shared-amount",
  "stale-source",
  "shared-number",
];

function source(id) {
  const a = mockOCR("normal");
  if (id === "shared-amount") {
    a.fields.paid.raw = "188.00";
    a.lines[a.fields.paid.line_index].text = "188.00";
  }
  if (id === "shared-number" || id === "stale-source") {
    a.fields.number.raw = "000128";
    if (id === "shared-number") a.lines[a.fields.number.line_index].text = "000128";
  }
  return a;
}

test("offline fault suite: one mock dispatch per case, identical read-only replay", async (t) => {
  const image = await readFile(new URL("../../testdata/normal.png", import.meta.url));
  const batch = ids.map((id) => ({ sample: { id }, a: source(id), image }));
  const live = run(batch, undefined, { faults: true });
  assert.equal(live.config.faults, true);
  assert.doesNotMatch(JSON.stringify(live), /DO_NOT_LOG/);
  const replay = run(
    batch,
    live.rows.map((r) => r.snapshot)
  );
  assert.deepEqual(replay.rows, live.rows);

  // Read the labels only after live and replay decisions are complete.
  const labels = JSON.parse(await readFile(new URL("../../eval/ocr-cases.json", import.meta.url)));
  const truth = labels.find((s) => s.id === "normal");
  const scored = live.rows.map((r, i) =>
    score({ ...truth, id: r.id, must_review: false }, batch[i].a, r)
  );
  const summary = summarize(scored);

  for (const [i, row] of live.rows.entries()) {
    await t.test(row.id, () => {
      const { id, snapshot: s, c, d } = row;
      const b = s.b;
      assert.equal(s.calls, 1);
      assert.equal(s.reserved_cents, 6);
      if (id === "timeout") {
        assert.equal(b.error, "vlm_timeout");
        assert.deepEqual(c, ["extraction_incomplete"]);
        assert.ok(d.includes("vlm_timeout") && d.includes("mock_cost_unknown"));
        assert.equal(s.status, "unknown");
        assert.equal(s.held_cents, 6);
        assert.equal(s.charged_cents, 0);
        assert.equal(s.usage, undefined);
        assert.equal(b.fields, null);
        return;
      }
      assert.equal(s.status, "settled");
      assert.equal(s.held_cents, 0);
      assert.equal(s.charged_cents, 4);
      assert.ok(s.usage.completion_tokens > 0);
      if (["invalid-json", "trailing-json", "empty-paid"].includes(id)) {
        assert.equal(b.error, "vlm_invalid_response");
        assert.equal(b.fields, null);
        assert.deepEqual(c, ["extraction_incomplete"]);
        assert.ok(d.includes("extraction_incomplete"));
        return;
      }
      assert.equal(b.error, undefined);
      if (id === "missing-box") {
        assert.deepEqual(c, []);
        assert.deepEqual(d, ["paid.invalid_location"]);
        assert.deepEqual(b.fields.paid.box, [0, 0, 0, 0]);
        return;
      }
      if (id.startsWith("missing-")) {
        const key = id.slice("missing-".length);
        assert.equal(b.fields[key], undefined);
        assert.equal(Object.keys(b.fields).length, 2);
        assert.ok(c.includes(key + ".missing_or_invalid"));
        assert.ok(d.includes(key + ".missing_or_invalid"));
        assert.equal(scored[i].B.filter((x) => x === "missing").length, 1);
        return;
      }
      assert.deepEqual(c, []);
      assert.deepEqual(scored[i].same_wrong, [id === "shared-amount" ? "paid" : "number"]);
      if (id === "shared-amount") assert.deepEqual(d, ["paid.discount_mismatch"]);
      if (id === "stale-source") assert.deepEqual(d, ["number.invalid_source"]);
      if (id === "shared-number") {
        assert.equal(b.fields.number.raw, "000128");
        assert.equal(row.number_evidence.digits, "000123");
        assert.deepEqual(d, ["number.pixel_mismatch"]);
      }
    });
  }

  assert.equal(summary.total, 11);
  assert.equal(summary.B.readable, 11);
  assert.deepEqual(summary.B.errors, { vlm_timeout: 1, vlm_invalid_response: 3 });
  assert.equal(summary.same_wrong_tickets, 3);
  assert.equal(summary.C.wrong_release, 3);
  assert.equal(summary.D.reviewed, 11);
  assert.equal(summary.D.wrong_release, 0);
  assert.equal(summary.D.wrong_release_rate, null);
  assert.equal(summary.D.false_blocks, 1);
  assert.equal(summary.mock_calls, 11);
  assert.equal(summary.mock_charged_cents, 40);
  assert.equal(summary.mock_held_cents, 6);
  assert.equal(summary.average_mock_cents_per_b, null);
});
