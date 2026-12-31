import assert from "node:assert/strict";
import test from "node:test";
import { mapReceipt, type Line } from "./fields.ts";

function line(text: string, x: number, y = 0, w = 50): Line {
  return { text, box: [x, y, w, 20], quad: [[x,y],[x+w,y],[x+w,y+20],[x,y+20]], confidence: 0.99 };
}

test("pairs by row regardless of detection order and retains the untrimmed detection", () => {
  const value = line("01230", 120);
  value.ink = [121, 2, 169, 19];
  const { fields, lines } = mapReceipt([value, line("小票号", 0)]);
  assert.equal(fields.number.raw, "01230");
  assert.equal(fields.number.line_index, 0);
  assert.equal(fields.number.label_line_index, 1);
  assert.deepEqual(fields.number.box, [121, 2, 48, 17]);
  assert.deepEqual(fields.number.detection_box, lines[0].box);
  assert.equal("ink" in lines[0], false);
});

test("unrelated rows, repeated values and duplicate labels do not fill an empty payment", () => {
  for (const extra of [
    [line("小计", 0, 40), line("99.00", 120, 40)],
    [line("99.00", 80), line("99.00", 180)],
    [line("实付", 0, 40), line("99.00", 120)],
    [line("138.00", 120, 16)],
  ]) {
    assert.equal(mapReceipt([line("实付", 0), ...extra]).fields.paid, undefined);
  }
  assert.equal(mapReceipt([]).error, "no_text");
});

test("combined labels require character evidence", () => {
  const row = line("实付：16.00", 0, 0, 80);
  assert.equal(mapReceipt([row]).fields.paid, undefined);
  row.glyphs = Array.from(row.text, (_, i) => [i * 10, 0, i * 10 + 10, 20]);
  const paid = mapReceipt([row]).fields.paid;
  assert.deepEqual(paid.box, [30, 0, 50, 20]);
  assert.equal(paid.line_index, paid.label_line_index);
});

test("refunds and foreign currency cannot satisfy supported scope", () => {
  const rows = [line("交易日期", 0), line("2026-10-11", 100), line("小票号", 0, 40),
    line("00001", 100, 40), line("实付", 0, 80), line("16.00", 100, 80)];
  assert.equal(mapReceipt(rows).scope, "single_cny_sale");
  for (const text of ["退款", "USD"]) assert.equal(mapReceipt([...rows, line(text, 0, 120)]).scope, "unknown");
});

test("pair received and change separately even in reversed detection order", () => {
  const rows = [line("回找：", 200), line("0.00", 300), line("实收人民币", 0), line("10.80", 100)];
  const { fields } = mapReceipt(rows);
  assert.equal(fields.paid.label, "实收人民币");
  assert.equal(fields.paid.raw, "10.80");
  assert.equal(fields.change.raw, "0.00");
  assert.equal(fields.paid.line_index, 3);
  for (const bad of [
    rows.slice(2), [...rows, line("实付款", 0, 50)],
    [rows[0], line("0.01", 300), rows[2], rows[3]],
    [...rows.slice(0,3), line("10.8", 100)],
    [rows[0], rows[1], rows[2], line("10.80", 100, 45)],
  ]) assert.equal(mapReceipt(bad).fields.paid, undefined);
});

test("no label invention or OCR correction, even with a unique candidate", () => {
  const rows = [line("2022.3.13", 0), line("流水号", 0, 40), line("00040", 100, 40),
    line("实付款", 0, 80), line("10.8", 100, 80)];
  const result = mapReceipt(rows);
  assert.equal(result.fields.number.raw, "00040");
  assert.equal(result.fields.date.label, "");
  assert.equal(result.scope, "unknown");
  assert.equal(mapReceipt([...rows,line("2022.3.14",0,120)]).fields.date,undefined);
  assert.equal(mapReceipt([...rows,line("单号",0,120)]).fields.number,undefined);
  assert.equal(mapReceipt([line("小票号",0),line("P0S001234567890123456",100)]).fields.number.raw,"P0S001234567890123456");
});
