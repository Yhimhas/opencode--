// Group A. Only the local OCR service sees the image. No calls to the jobs API.
import { readFile, writeFile } from "node:fs/promises";
import { dirname, resolve } from "node:path";

const fields = ["date", "number", "paid"];
const threshold = 0.5;

function validBox(box) {
  return Array.isArray(box) && box.length === 4 && box.every(Number.isSafeInteger)
    && box[0] >= 0 && box[1] >= 0 && box[2] > 0 && box[3] > 0;
}

function iou([x, y, w, h], [a, b, u, v]) {
  const dx = Math.max(0, Math.min(x + w, a + u) - Math.max(x, a));
  const dy = Math.max(0, Math.min(y + h, b + v) - Math.max(y, b));
  const overlap = dx * dy;
  return overlap / (w * h + u * v - overlap);
}

// A label and a value may be returned as separate lines in either order.
function readingOrder(lines) {
  const center = ({ box }) => box[1] + box[3] / 2;
  const rows = [];
  for (const line of [...lines].sort((a, b) => center(a) - center(b))) {
    const row = rows.at(-1);
    if (row && center(line) - center(row[0]) <= Math.min(line.box[3], row[0].box[3]) / 2) {
      row.push(line);
    } else {
      rows.push([line]);
    }
  }
  return rows.map(row => row.sort((a, b) => a.box[0] - b.box[0]).map(l => l.text).join(" "));
}

function tokens(lines) {
  const text = lines.join(" ").normalize("NFKC");
  return {
    chars: [...text.replace(/\s/gu, "")],
    words: text.match(/[A-Za-z0-9]+|\S/gu) ?? [],
  };
}

// Levenshtein edit distance with one row of working memory.
function countEdits(reference, actual) {
  const row = Array.from({ length: actual.length + 1 }, (_, i) => i);
  for (const token of reference) {
    let diagonal = row[0]++;
    for (let j = 1; j < row.length; j++) {
      const above = row[j];
      row[j] = Math.min(above + 1, row[j - 1] + 1, diagonal + Number(token !== actual[j - 1]));
      diagonal = above;
    }
  }
  return { edits: row.at(-1), total: reference.length };
}

function validManifest(samples) {
  const ids = new Set();
  return Array.isArray(samples) && samples.length > 0 && samples.every(sample => {
    if (!sample || typeof sample.id !== "string" || !sample.id || ids.has(sample.id)) return false;
    ids.add(sample.id);
    return typeof sample.image === "string" && sample.image.length > 0 &&
      Array.isArray(sample.lines) && sample.lines.every(line => typeof line === "string") &&
      fields.every(key => {
        const field = sample.fields?.[key];
        return field === null || (typeof field?.raw === "string" && field.raw !== "" && validBox(field.box));
      });
  });
}

export async function recognize(file) {
  let body;
  try {
    body = await readFile(file);
  } catch {
    return { failure: "image_unreadable" };
  }
  try {
    const res = await fetch("http://127.0.0.1:3000/extract", {
      method: "POST", headers: { "Content-Type": "application/octet-stream" },
      body, redirect: "error", signal: AbortSignal.timeout(20000),
    });
    if (!res.ok) return { failure: "http_" + res.status };
    const out = await res.json();
    if (!out?.version?.startsWith("rapidocr-")) return { failure: "unexpected_ocr_engine" };
    if (out.error && out.error !== "no_text") return { failure: "engine_error" };
    if (!Array.isArray(out.lines) || !out.lines.every(l => validBox(l?.box) && typeof l.text === "string")
        || !out.fields || typeof out.fields !== "object" || Array.isArray(out.fields)) {
      return { failure: "invalid_response" };
    }
    return out;
  } catch (err) {
    return { failure: err.name === "TimeoutError" ? "timeout" : "request_or_response_error" };
  }
}

export function evaluate(sample, response) {
  const expected = tokens(sample.lines);
  const actual = tokens(readingOrder(response.lines ?? []));
  const scores = {};
  for (const key of fields) {
    const target = sample.fields[key];
    const found = response.fields?.[key];
    if (!target) {
      scores[key] = { absent: true, correctly_empty: !response.failure && !found };
      continue;
    }
    const exact = target.raw === found?.raw;
    const box = validBox(found?.box) ? found.box : null;
    const overlap = box ? iou(target.box, box) : 0;
    const located = overlap >= threshold;
    const detection = validBox(found?.detection_box) ? found.detection_box : box;
    const detection_iou = detection ? iou(target.box, detection) : 0;
    scores[key] = { exact, iou: overlap, located, joint: exact && located, box,
      detection_iou, detection_box: detection };
  }
  return {
    id: sample.id,
    version: response.version,
    failure: response.failure,
    no_text: response.error === "no_text",
    line_count: response.lines?.length ?? 0,
    cer: expected.chars.length ? countEdits(expected.chars, actual.chars) : null,
    wer: expected.words.length ? countEdits(expected.words, actual.words) : null,
    fields: scores,
  };
}

function ratio(n, d) {
  return d === 0 ? null : n / d;
}

function summarizeFields(scores) {
  const present = scores.filter(f => !f.absent);
  const absent = scores.filter(f => f.absent);
  const exact = present.filter(f => f.exact).length;
  const located = present.filter(f => f.located).length;
  const joint = present.filter(f => f.joint).length;
  return {
    total: present.length,
    exact, exact_rate: ratio(exact, present.length),
    detection_located: present.filter(f => f.detection_iou >= threshold).length,
    detection_mean_iou: ratio(present.reduce((sum, f) => sum + f.detection_iou, 0), present.length),
    mean_iou: ratio(present.reduce((sum, f) => sum + f.iou, 0), present.length),
    located, located_rate: ratio(located, present.length),
    joint, joint_rate: ratio(joint, present.length),
    expected_empty: absent.length, correctly_empty: absent.filter(f => f.correctly_empty).length,
  };
}

export function summarize(cases) {
  const errors = key => {
    const edits = cases.reduce((sum, c) => sum + (c[key]?.edits ?? 0), 0);
    const total = cases.reduce((sum, c) => sum + (c[key]?.total ?? 0), 0);
    return { edits, total, rate: ratio(edits, total) };
  };
  return {
    total: cases.length,
    failed: cases.filter(c => c.failure).length,
    cer: errors("cer"), wer: errors("wer"),
    fields: summarizeFields(cases.flatMap(c => Object.values(c.fields))),
    by_field: Object.fromEntries(fields.map(k => [k, summarizeFields(cases.map(c => c.fields[k]))])),
  };
}

async function main() {
  const save = process.argv[2] === "--save";
  if (process.argv.length > 3) throw Error("Pass either --save or a manifest path");
  const defaultPath = resolve(import.meta.dirname, "../eval/ocr-cases.json");
  const manifest = save ? defaultPath : resolve(process.argv[2] ?? defaultPath);
  const samples = JSON.parse((await readFile(manifest, "utf8")).replace(/^\uFEFF/, ""));
  if (!validManifest(samples)) throw Error("Invalid manifest");
  const cases = [];
  for (const sample of samples) {
    const response = await recognize(resolve(dirname(manifest), sample.image));
    cases.push(evaluate(sample, response));
  }
  const summary = summarize(cases);
  const report = {
    group: "A", iou_threshold: threshold,
    cer_policy: "NFKC，去除空白后逐 Unicode 码点计数",
    wer_policy: "NFKC，连续 ASCII 字母与数字为一词，汉字与标点逐字计数，忽略空白",
    field_policy: "原值严格相等，定位按 IoU 达标，联合命中要求两者均满足。标注为空的字段另计。",
    summary, cases,
  };
  const data = JSON.stringify(report, null, 2);
  if (save && !summary.failed) {
    await writeFile(resolve(dirname(defaultPath), "ocr-report.json"), data + "\n");
    console.log(JSON.stringify(summary, null, 2));
  } else {
    console.log(data);
  }
  if (summary.failed) process.exitCode = 1;
}

if (import.meta.main) {
  main().catch(() => {
    console.error("评测未完成，请检查本地清单的路径、JSON 格式、唯一 ID 及字段标注。");
    process.exitCode = 1;
  });
}
