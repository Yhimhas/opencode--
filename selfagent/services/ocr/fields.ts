type Box = [number, number, number, number]; // x, y, width, height
export type Line = {
  text: string;
  box: Box;
  quad: [number, number][];
  confidence: number | null;
  glyphs?: [number, number, number, number][]; // left, top, right, bottom
  ink?: [number, number, number, number] | null;
};

const money = /^[¥￥]?\s*\d{1,12}(?:\.\d{1,2})?$/;
const specs = {
  date: { labels: ["交易日期", "交易时间", "销售时间", "日期", "时间"], pattern: /^(?:\d{4}|\d{2})([-./])\d{1,2}\1\d{1,2}$/ },
  number: { labels: ["小票号", "流水号", "单号"], pattern: /^[A-Za-z0-9-]{1,64}$/ },
  paid: { labels: ["实付金额", "实付款", "实付"], pattern: money },
  received: { labels: ["实收人民币", "实收金额", "实收"], pattern: money },
  due: { labels: ["应收金额", "应付金额", "应付款", "应付", "应收"], pattern: money },
  total: { labels: ["总金额", "合计"], pattern: money },
  change: { labels: ["找零金额", "找零", "回找"], pattern: money },
  subtotal: { labels: ["小计"], pattern: money },
  discount: { labels: ["优惠金额", "优惠"], pattern: money },
};
type Field = {
  raw: string;
  label: string;
  page: number;
  box: Box;
  detection_box: Box;
  confidence: number | null;
  line_index: number;
  label_line_index: number;
};

function rightOf(label: Box, value: Box) {
  const [x, y, w, h] = label;
  const [vx, vy, , vh] = value;
  const overlap = Math.min(y + h, vy + vh) - Math.max(y, vy);
  return vx >= x + w * 0.8 && overlap >= 0.5 * Math.min(h, vh)
    && Math.abs(y + h / 2 - vy - vh / 2) <= Math.max(h, vh) * 0.5;
}

function inlineBox(line: Line, raw: string): Box | undefined {
  if (!line.glyphs || line.glyphs.length !== [...line.text].length) return;
  const start = [...line.text.slice(0, line.text.lastIndexOf(raw))].length;
  const chars = line.glyphs.slice(start, start + [...raw].length);
  if (!chars.length || chars.some(([x, y, r, b]) => r <= x || b <= y)) return;
  const left = Math.min(...chars.map(c => c[0]));
  const top = Math.min(...chars.map(c => c[1]));
  const right = Math.max(...chars.map(c => c[2]));
  const bottom = Math.max(...chars.map(c => c[3]));
  return [left, top, right - left, bottom - top];
}

function trimMargins([x, y, w, h]: Box, ink: Line["ink"]): Box {
  if (!ink) return [x, y, w, h];
  const left = Math.max(x, ink[0]);
  const top = Math.max(y, ink[1]);
  const width = Math.min(x + w, ink[2]) - left;
  const height = Math.min(y + h, ink[3]) - top;
  if (width < w * 0.6 || height < h * 0.35) return [x, y, w, h];
  return [left, top, width, height];
}

export function mapReceipt(detections: Line[]) {
  const fields: Record<string, Field> = {};
  const lines = detections.map(({ glyphs, ink, ...line }) => line);
  const anchors = lines.flatMap((line, index) => {
    const text = line.text.trimStart();
    for (const [name, spec] of Object.entries(specs)) {
      const label = spec.labels.find(s => text.startsWith(s));
      if (!label) continue;
      const tail = text.slice(label.length).replace(/^\s*[:：]{0,2}\s*/, "").trimEnd();
      return [{ name, label, index, tail }];
    }
    return [];
  });
  const has = (name: string) => anchors.some(a => a.name === name);
  for (const [name, { pattern }] of Object.entries(specs)) {
    const matches = anchors.filter(a => a.name === name);
    if (matches.length !== 1) continue;
    const { index, tail, label } = matches[0];
    const anchor = lines[index];
    // A second label starts a new column, e.g. 实收 10.00 回找 0.00.
    const boundary = Math.min(...anchors.filter(a => a.index !== index &&
      rightOf(anchor.box, lines[a.index].box)).map(a => lines[a.index].box[0]));
    const adjacent = lines.flatMap((line, j) =>
      j !== index && line.box[0] < boundary && rightOf(anchor.box, line.box) &&
      !/^[:：]$/.test(line.text.trim()) ? [j] : []);
    if (tail ? adjacent.length > 0 : adjacent.length !== 1) continue;
    const source = tail ? index : adjacent[0];
    const value = detections[source];
    const raw = tail || value.text.trim();
    if (!pattern.test(raw)) continue;
    const box = tail ? inlineBox(value, raw) : value.box;
    if (!box) continue;
    fields[name] = {
      raw, label, page: 1, box: trimMargins(box, value.ink), detection_box: box,
      confidence: value.confidence,
      line_index: source, label_line_index: index,
    };
  }
  // Unlabelled dates are candidates only. Do not invent a label or authorize release.
  if (!has("date")) {
    const dates = detections.flatMap((l, i) => /^\d{4}([./-])\d{1,2}\1\d{1,2}$/.test(l.text.trim()) ? [i] : []);
    if (dates.length === 1) {
      const i = dates[0], l = detections[i];
      fields.date = { raw: l.text.trim(), label: "", page: 1, box: trimMargins(l.box, l.ink),
        detection_box: l.box, confidence: l.confidence, line_index: i, label_line_index: i };
    }
  }
  if (!has("paid") && fields.received && /^[¥￥]?\s*\d{1,12}\.\d{2}$/.test(fields.received.raw)
      && /^[¥￥]?\s*0(?:\.0{1,2})?$/.test(fields.change?.raw ?? "")) {
    fields.paid = fields.received;
  }
  const issues = ["received", "change", "due", "discount"].filter(k => has(k) && !fields[k])
    .map(k => k + ".ambiguous_or_invalid");
  const excluded = lines.some(l => /退款|退货|作废|美元|港币|欧元|USD|EUR|HKD|[$€]/iu.test(l.text));
  const scope = !excluded && !issues.length && fields.date?.label && fields.number && fields.paid
    ? "single_cny_sale" : "unknown";
  return { scope, fields, lines, issues, ...(!lines.length && { error: "no_text" }) };
}
