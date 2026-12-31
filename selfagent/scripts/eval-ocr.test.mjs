import assert from "node:assert/strict";
import test from "node:test";
import { evaluate, summarize } from "./eval-ocr.mjs";

const sample = {
  id: "a", lines: ["小票号 00013", "实付 14.00"],
  fields: {
    date: null,
    number: { raw: "00013", box: [70, 10, 50, 20] },
    paid: { raw: "14.00", box: [70, 50, 50, 20] },
  },
};
const output = {
  lines: [
    { text: "14.00", box: [70, 50, 50, 20] },
    { text: "实付", box: [10, 51, 50, 20] },
    { text: "０００１３", box: [70, 10, 50, 20] },
    { text: "小票号", box: [10, 12, 50, 20] },
  ],
  fields: {
    number: { raw: "00013", box: [70, 10, 50, 20] },
    paid: { raw: "14.00", box: [70, 50, 100, 20] },
  },
};

test("按行排序，全文 NFKC 归一，IoU 恰好 0.5 计为定位正确", () => {
  const result = evaluate(sample, output);
  assert.deepEqual(result.cer, { total: 15, edits: 0 });
  assert.deepEqual(result.wer, { total: 9, edits: 0 });
  assert.equal(result.fields.paid.iou, 0.5);
  const { fields } = summarize([result]);
  assert.equal(fields.joint, 2);
  assert.equal(fields.correctly_empty, 1);
  assert.equal(fields.mean_iou, 0.75);
  assert.equal(JSON.stringify(result).includes("00013"), false);
});

test("错字与错位独立计数，不能视作联合命中", () => {
  const wrong = structuredClone(output);
  wrong.lines[2].text = "13";
  wrong.fields.number.raw = "13";
  wrong.fields.paid.box = [70, 10, 50, 20];
  wrong.fields.date = wrong.fields.number;
  const result = evaluate(sample, wrong);
  assert.equal(result.cer.edits, 3);
  assert.equal(result.wer.edits, 1);
  const { fields } = summarize([result]);
  assert.equal(fields.exact, 1);
  assert.equal(fields.located, 1);
  assert.equal(fields.joint, 0);
  assert.equal(fields.correctly_empty, 0);
});

test("识别失败不剔除，空字段不能因引擎失败计为正确", () => {
  const summary = summarize([evaluate(sample, output), evaluate(sample, { failure: "timeout" })]);
  assert.equal(summary.failed, 1);
  assert.equal(summary.cer.rate, 0.5);
  assert.equal(summary.wer.rate, 0.5);
  assert.equal(summary.fields.exact_rate, 0.5);
  assert.equal(summary.fields.correctly_empty, 1);
  assert.equal(summary.by_field.date.joint_rate, null);
});
