// Archived test adapter. Only loaded when OCR_ENGINE=fixture is explicitly selected.
import { createHash } from "node:crypto";

type Field = {
  raw: string;
  label: string;
  page: number;
  box: [number, number, number, number];
  confidence: number | null;
};

const fixtures = new Map([
  ["c843c9661f8e379fba8cad0e85b3cd15305e0fc12e104dc4b30fc0280e95396f", "000123"],
  ["eb756362fcdb1c7d3003f3c779ba24cad644560b99e68e3f639da1defd49b967", "000124"],
]);

export const version = "fixture-ocr-v1";

export function extract(data: Buffer) {
  const digest = createHash("sha256").update(data).digest("hex");
  const number = fixtures.get(digest);
  if (!number) return { version, scope: "unknown", fields: {}, error: "no_fixture" };
  const fields: Record<string, Field> = {
    date: { raw: "2026-12-20", label: "交易日期", page: 1, box: [300, 80, 150, 36], confidence: null },
    number: { raw: number, label: "小票号", page: 1, box: [300, 128, 100, 36], confidence: null },
    paid: { raw: "138.00", label: "实付", page: 1, box: [300, 272, 100, 36], confidence: null },
  };
  return { version, scope: "single_cny_sale", fields };
}
