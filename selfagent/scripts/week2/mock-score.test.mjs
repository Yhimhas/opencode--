import test from "node:test";
import assert from "node:assert/strict";
import { score, summarize } from "./mock-score.mjs";

const fields = { date: { raw: "2026-12-20" }, number: { raw: "000123" }, paid: { raw: "138.00" } };
const sample = { id: "t", fields, must_review: false };
const snapshot = { b: { fields }, calls: 1, status: "settled", charged_cents: 4, held_cents: 0 };

test("failure stays in the denominator, zero releases have no error rate", () => {
  const row = score(
    sample,
    { fields },
    {
      snapshot: {
        ...snapshot,
        b: { error: "vlm_timeout" },
        status: "unknown",
        held_cents: 6,
        charged_cents: 0,
      },
      c: ["failed"],
      d: ["failed"],
    }
  );
  const m = summarize([row]);
  assert.equal(m.B.readable, 1);
  assert.equal(m.B.ticket_accuracy, 0);
  assert.equal(m.B.errors.vlm_timeout, 1);
  assert.equal(m.D.wrong_release_rate, null);
  assert.equal(m.D.review_rate, 1);
  assert.equal(m.average_mock_cents_per_b, null);
  assert.equal(m.mock_held_cents, 6);
});

test("separate shared errors, false blocks and mandatory review, charge once", () => {
  const wrong = { fields: { ...fields, number: { raw: "O00123" } } };
  const shared = score(sample, wrong, { snapshot: { ...snapshot, b: wrong }, c: [], d: [] });
  const forced = score(
    { ...sample, must_review: true },
    { fields },
    { snapshot, c: [], d: ["conflict"] }
  );
  const blocked = score(sample, { fields }, { snapshot, c: [], d: ["wrong_row", "wrong_row"] });
  const m = summarize([shared, forced, blocked]);
  assert.deepEqual(shared.same_wrong, ["number"]);
  assert.equal(m.C.wrong_release, 2);
  assert.equal(m.D.wrong_release_rate, 1);
  assert.equal(m.D.mandatory_reviewed, 1);
  assert.equal(m.d_additional_false_blocks, 1);
  assert.equal(m.d_prevented_wrong_releases, 1);
  assert.deepEqual(m.D.false_block_reasons, { wrong_row: 1 });
  assert.equal(m.mock_charged_cents, 12);
  assert.deepEqual(m.standalone_mock_cents, { A: 0, B: 12, C: 12, D: 12 });
  assert.equal(m.online_p95_ms, null);
});

test("unreadable payment cannot count as a correct ticket or a false block", () => {
  const target = { ...sample, must_review: true, fields: { ...fields, paid: null } };
  const row = score(target, { fields: target.fields }, { snapshot, c: ["unsafe"], d: ["unsafe"] });
  const m = summarize([row]);
  assert.equal(m.B.fields.filled, 1);
  assert.equal(m.B.ticket_accuracy, null);
  assert.equal(m.C.false_blocks, 0);
  assert.doesNotMatch(JSON.stringify(row), /000123|138\.00|2026-12/);
});
