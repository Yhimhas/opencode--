// Render only the public synthetic set. Never embed a private input or an OCR transcript.
import { readFile, writeFile } from "node:fs/promises";
import { strict as assert } from "node:assert";

const path = file => new URL("../eval/" + file, import.meta.url);
const read = async file => JSON.parse((await readFile(path(file), "utf8")).replace(/^\uFEFF/, ""));
const cases = await read("ocr-cases.json");
const report = await read("ocr-report.json");
const { summary: s } = report;
const f = s.fields;
const titles = { normal: "双栏小票", conflict: "小计与实付", reordered: "字段换序", inline: "同行标签", "missing-paid": "实付空缺" };
const labels = { date: "交易日期", number: "小票号", paid: "实付" };
const fmt = n => n == null ? "—" : n.toFixed(3);
function rect(box, name) {
  if (!box) return "";
  assert.ok(box.length === 4 && box.every(Number.isInteger));
  const [x,y,w,h] = box;
  return `<rect class="${name}" x="${x}" y="${y}" width="${w}" height="${h}" />`;
}

assert.equal(cases.length, report.cases.length);
const items = cases.map((sample, index) => {
  assert.ok(Object.hasOwn(titles, sample.id));
  assert.match(sample.image, /^\.\.\/testdata\/(ocr\/)?[a-z-]+\.(jpg|png)$/);
  const result = report.cases.find(c => c.id === sample.id);
  assert.ok(result && !result.failure);
  let boxes = "";
  const rows = Object.entries(labels).map(([key,label]) => {
    const target = sample.fields[key];
    const m = result.fields[key];
    if (!target) return `<tr><td>${label}</td><td colspan="3">${m.correctly_empty ? "空值保留" : "误填"}</td></tr>`;
    assert.match(target.raw, /^[A-Za-z0-9./-]+$/);
    boxes += rect(m.detection_box,"detect") + rect(m.box,"final") + rect(target.box,"truth");
    return `<tr><td>${label}</td><td>${target.raw}</td><td>${fmt(m.detection_iou)}</td><td class="${m.joint ? "good" : "miss"}">${fmt(m.iou)}</td></tr>`;
  }).join("");
  return `<section>
    <figure><img src="${sample.image}" alt="${titles[sample.id]}"><svg aria-hidden="true">${boxes}</svg></figure>
    <div><small>0${index+1}　/　${sample.id}</small><h2>${titles[sample.id]}</h2>
    <table><thead><tr><th>字段</th><th>标注值</th><th>初始 IoU</th><th>最终 IoU</th></tr></thead><tbody>${rows}</tbody></table>
    <p>识别出 ${result.line_count} 个文本区域，字符编辑距离 ${result.cer.edits}。</p></div>
  </section>`;
}).join("\n");

await writeFile(path("ocr-report.html"), `<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>小票 OCR 字段定位验证</title>
<style>
*{box-sizing:border-box}body{margin:0 auto;padding:42px 5vw;max-width:1260px;background:#f6f8fb;color:#142033;font:16px/1.65 system-ui,"Microsoft YaHei",sans-serif;font-variant-numeric:tabular-nums}
h1,h2,p{margin:6px 0 14px}h1{font-size:clamp(25px,4vw,38px)}h2{font-size:24px}
small{font:600 13px monospace;letter-spacing:.06em;color:#415679}p{color:#4a5d72;font-size:14px}
header{padding-bottom:16px}nav{position:sticky;top:0;z-index:2;background:#f6f8fbf7;border-block:1px solid #cdd6e3;padding:13px 0;display:flex;gap:10px 28px;flex-wrap:wrap}
label{cursor:pointer;font-size:14px;font-weight:600}input{accent-color:currentColor;vertical-align:middle;margin:0 7px 3px 0}
section{display:grid;grid-template-columns:1.25fr 1fr;gap:4%;align-items:center;padding:32px 0;border-bottom:1px solid #cdd6e3}
figure{margin:0;position:relative;background:white;outline:1px solid #e3e8ed}img,svg{display:block;width:100%}
svg{position:absolute;inset:0;height:100%;fill:none}rect{stroke:currentColor;stroke-width:1.8;vector-effect:non-scaling-stroke}
.truth{color:#5f3dc4;stroke-dasharray:4 3}.detect{color:#bd5700}.final,.good{color:#006d54}.good,.miss{font-weight:700}.miss{color:#ae2a36}
body:has(#truth:not(:checked)) rect.truth,body:has(#detect:not(:checked)) rect.detect,body:has(#final:not(:checked)) rect.final{display:none}
table{width:100%;border-collapse:collapse;text-align:right;font-size:14px}th,td{border-bottom:1px solid #dce2eb;padding:10px 0}th:first-child,td:first-child{text-align:left}th{font-weight:500;color:#4a5d72}
@media(max-width:900px){section{grid-template-columns:1fr;gap:22px}nav{gap:14px}label{font-size:13px}}
</style></head><body>
<header><small>SELFAGENT　 /　 RAPIDOCR　 /　 A 组</small>
<h1>小票 OCR 字段定位验证</h1>
<strong>${s.total} 张合成样本，${f.exact} / ${f.total} 个有值字段识别正确，${f.joint} 个同时满足定位要求。</strong>
<p>在 IoU ≥ ${report.iou_threshold} 时，定位命中由 ${f.detection_located} 个提高至 ${f.located} 个，平均 IoU 从 ${fmt(f.detection_mean_iou)} 提高至 ${fmt(f.mean_iou)}。结果仅用于开发回归，未覆盖真实拍摄条件。</p>
</header>
<nav aria-label="定位图层"><label class="final"><input id="final" type="checkbox" checked>最终字段框</label>
<label class="detect"><input id="detect" type="checkbox" checked>初始检测框</label>
<label class="truth"><input id="truth" type="checkbox">人工标注框</label></nav>
<main>${items}</main>
<p>IoU 是预测框与标注框的交集面积除以并集面积。最终 IoU 列用绿色标记原值一致且定位达标的字段。空字段单独检查误填。</p>
<script>
for(const img of document.images) {
  const align = () => img.nextElementSibling.setAttribute("viewBox","0 0 "+img.naturalWidth+" "+img.naturalHeight);
  if (img.complete) align(); else img.addEventListener("load",align);
}
</script></body></html>\n`);
