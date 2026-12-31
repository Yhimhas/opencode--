// Hand-authored synthetic OCR detections. No imports from B or the score labels.
import { mapReceipt } from "../../services/ocr/fields.ts";

const standard = (number) => [
  ["交易日期", "2026-12-20", 305, 87, 130, 18],
  ["小票号", number, 305, 135, 82, 18],
  ["小计", "188.00", 305, 183, 74, 18],
  ["优惠", "50.00", 305, 231, 65, 18],
  ["实付", "138.00", 305, 279, 74, 18],
];

const rows = {
  normal: standard("000123"),
  conflict: standard("000124"),
  reordered: [
    ["小票号", "00087152", 445, 107, 158, 28],
    ["交易日期", "2026-04-18", 445, 181, 188, 28],
    ["实付", "237.80", 445, 403, 106, 28],
  ],
  inline: [
    ["交易日期", "2026-07-09", 159, 67, 141, 22],
    ["小票号", "0015067", 132, 113, 105, 22],
    ["实付", "76.00", 106, 251, 66, 22],
  ],
  "missing-paid": [
    ["交易日期", "2026-10-25", 349, 96, 165, 25],
    ["小票号", "000932", 348, 160, 105, 25],
    ["实付", null, 350, 353, 0, 25],
  ],
};

function line(text, x, y, w, h) {
  return {
    text,
    box: [x, y, w, h],
    confidence: null,
    quad: [
      [x, y],
      [x + w, y],
      [x + w, y + h],
      [x, y + h],
    ],
  };
}

export function mockOCR(id) {
  const lines = rows[id].flatMap(([label, raw, x, y, w, h]) => [
    line(label, 10, y, 80, h),
    ...(raw ? [line(raw, x, y, w, h)] : []),
  ]);
  return { version: "mock-lines-v1/receipt-v3", ...mapReceipt(lines) };
}
