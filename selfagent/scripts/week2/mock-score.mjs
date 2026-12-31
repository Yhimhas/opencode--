// Only the scorer sees labels and must_review. Decisions are already frozen.
const keys = ["date", "number", "paid"];
const count = (rows, pred) => rows.filter(pred).length;
const rate = (n, d) => (d ? n / d : null);

function fieldStates(sample, response) {
  return keys.map((key) => {
    if (response.error || response.failure) return "failed";
    const target = sample.fields[key],
      found = response.fields?.[key];
    if (!target) return found ? "filled" : "empty";
    if (!found) return "missing";
    return target.raw === found.raw ? "exact" : "wrong";
  });
}

export function score(sample, a, { snapshot, c, d }) {
  const { b, calls, status, charged_cents, held_cents } = snapshot;
  const A = fieldStates(sample, a),
    B = fieldStates(sample, b);
  const same_wrong = keys.filter(
    (key, i) =>
      ["wrong", "filled"].includes(A[i]) && A[i] === B[i] && a.fields[key].raw === b.fields[key].raw
  );
  return {
    id: sample.id,
    trap: sample.trap ?? null,
    must_review: sample.must_review,
    readable: keys.every((k) => !!sample.fields[k]),
    A,
    B,
    a_error: a.failure || a.error || null,
    b_error: b.error || null,
    C: [...new Set(c)],
    D: [...new Set(d)],
    same_wrong,
    calls,
    status,
    charged_cents,
    held_cents,
  };
}

function frequencies(values) {
  const result = {};
  for (const key of values) result[key] = (result[key] ?? 0) + 1;
  return result;
}

function extraction(rows, group) {
  const readable = rows.filter((r) => r.readable);
  const fields = rows.flatMap((r) => r[group]);
  const exact = count(readable, (r) => r[group].every((v) => v === "exact"));
  return {
    fields: frequencies(fields),
    readable: readable.length,
    all_exact: exact,
    ticket_accuracy: rate(exact, readable.length),
    errors: frequencies(rows.map((r) => (group === "A" ? r.a_error : r.b_error)).filter(Boolean)),
  };
}

const safe = (r) => !r.must_review && r.B.every((v) => v === "exact");
function decisions(rows, group) {
  const released = rows.filter((r) => !r[group].length);
  const blocked = rows.filter((r) => r[group].length);
  const wrong = count(released, (r) => !safe(r));
  const falseBlocks = blocked.filter(safe);
  return {
    released: released.length,
    release_rate: rate(released.length, rows.length),
    reviewed: blocked.length,
    review_rate: rate(blocked.length, rows.length),
    wrong_release: wrong,
    wrong_release_rate: rate(wrong, released.length),
    mandatory: count(rows, (r) => r.must_review),
    mandatory_reviewed: count(blocked, (r) => r.must_review),
    false_blocks: falseBlocks.length,
    false_block_reasons: frequencies(falseBlocks.flatMap((r) => r[group])),
    reasons: frequencies(blocked.flatMap((r) => r[group])),
  };
}

export function summarize(rows) {
  const sum = (key) => rows.reduce((total, r) => total + r[key], 0);
  const charged = sum("charged_cents"),
    held = sum("held_cents");
  const extra = rows.filter((r) => !r.C.length && r.D.length);
  return {
    total: rows.length,
    A: extraction(rows, "A"),
    B: extraction(rows, "B"),
    C: decisions(rows, "C"),
    D: decisions(rows, "D"),
    d_additional_blocks: extra.length,
    d_additional_false_blocks: count(extra, safe),
    d_prevented_wrong_releases: count(extra, (r) => !safe(r)),
    same_wrong_tickets: count(rows, (r) => r.same_wrong.length),
    mock_calls: sum("calls"),
    mock_charged_cents: charged,
    mock_held_cents: held,
    standalone_mock_cents: { A: 0, B: charged, C: charged, D: charged },
    average_mock_cents_per_b: held ? null : rate(charged, rows.length),
    statuses: frequencies(rows.map((r) => r.status)),
    online_p95_ms: null,
  };
}
