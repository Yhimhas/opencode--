// Local-only visual review of the two unsealed splits. No personal data in the public report.
import assert from "node:assert/strict";
import { join, resolve } from "node:path";
import { readFile, writeFile } from "node:fs/promises";
import { root, hash, splits, loadCases, verifySeal } from "./collect.mjs";

await verifySeal();
const report = JSON.parse(await readFile(resolve(import.meta.dirname,"../../eval/week1/baseline.json")));
const rows = [];
for (const split of splits) {
  for (const sample of await loadCases(split)) {
    const score = report[split].cases.find(r=>r.id === sample.id);
    const data = await readFile(join(root,"cache",split,sample.id+".json"));
    assert.equal(hash(data),score.response_sha256);
    const { response } = JSON.parse(data);
    rows.push({ id:sample.id, image:split+"/"+sample.image, width:sample.width, height:sample.height,
      truth:sample.fields, trap:sample.trap, predicted:response.fields ?? {}, lines:response.lines ?? [] });
  }
}

const output = `<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src 'self' file:; style-src 'unsafe-inline'; script-src 'unsafe-inline'">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>小票复核 · 第 1 周</title>
<style>
*{box-sizing:border-box}
body{max-width:1260px;margin:0 auto;background:#f3f5f7;padding:18px 4vw 28px;color:#193041;font:15px/1.6 system-ui,"Microsoft YaHei",sans-serif}
h1{font-size:24px;margin:0}h2{font-size:18px;margin:10px 0}
header,nav,aside{display:flex;flex-wrap:wrap;align-items:center;gap:10px 16px}
header{justify-content:space-between}nav{padding:14px 0;border-bottom:1px solid #cad3da}
button,select{font:inherit;border:1px solid #bfcad3;border-radius:6px;padding:5px 14px;background:white;color:inherit}
label,button,select{cursor:pointer}button:disabled{opacity:.4}
main{display:grid;grid-template-columns:1fr 1fr;gap:3%;align-items:start;padding-top:20px}
figure{position:relative;margin:auto;max-width:100%;background:white;outline:1px solid #d5dde4}
img,svg{width:100%;display:block}svg{position:absolute;inset:0;height:100%;fill:none;pointer-events:none}
rect{stroke:currentColor;stroke-width:1.6;vector-effect:non-scaling-stroke}
.truth{color:#7b32b4;stroke-dasharray:3 2}.predicted{color:#00835e}.line{color:#b95413}
small,p{color:#536678}p{font-size:13px}
table{border-collapse:collapse;width:100%;font-size:14px;text-align:left;table-layout:fixed}
th,td{border-bottom:1px solid #d6dfe6;padding:8px 3px;overflow-wrap:anywhere}
th:first-child{width:20%}td{font-family:monospace,system-ui}td.bad{color:#ac2800}
#transcript{white-space:pre-wrap;overflow-wrap:anywhere;padding:12px;background:white;max-height:38vh;overflow:auto}
@media(max-width:780px){main{grid-template-columns:1fr;gap:16px}figure{max-width:90%}nav{gap:8px}}
</style></head><body>
<header><h1>小票复核 · 第 1 周</h1><small>仅限本地使用 · 30 张开发票与 12 张陷阱票</small></header>
<nav><button id="prev">上一张</button><select id="pick" aria-label="样本"></select><button id="next">下一张</button><span id="count"></span></nav>
<main><figure><img id="img" alt="脱敏小票"><svg id="svg"></svg></figure>
<section><aside>
<label class="line"><input id="lines" type="checkbox">OCR 行框</label>
<label class="predicted"><input id="predict" type="checkbox" checked>映射框</label>
<label class="truth"><input id="gold" type="checkbox">显示标注</label></aside>
<h2 id="case"></h2>
<table><thead><tr><th>字段</th><th>原固定映射</th><th>参考标注</th></tr></thead><tbody id="fields"></tbody></table>
<p>先核对票面，再勾选「显示标注」。虚线为源标注推算的数值区。实付缺失、遮挡或移位时需人工复核。</p>
<h2>OCR 原文与行置信度</h2><div id="transcript"></div>
<p>此页仅供查看，不写回标注。图片、流水号与文本可能关联交易，请勿外发。</p>
</section></main>
<script>
const data=${JSON.stringify(rows).replaceAll("<","\\u003c")};
const el = id=>document.getElementById(id);
const codes={obscured:'金额遮挡',empty:'空字段',repeated:'重复金额',displaced:'数字移位'};
const picker=el('pick');
data.forEach(r=>picker.add(new Option(r.id,r.id)));
function box(b,kind){
 if(!b)return;
 const r=document.createElementNS('http://www.w3.org/2000/svg','rect');
 ['x','y','width','height'].forEach((n,i)=>r.setAttribute(n,b[i]));
 r.setAttribute('class',kind);el('svg').append(r);
}
function show(){
 const i=picker.selectedIndex, row=data[i], gold=el('gold').checked;
 el('count').textContent=(i+1)+' / '+data.length;
 el('prev').disabled=i===0;el('next').disabled=i===data.length-1;
 el('case').textContent=row.id+'　'+(row.trap?codes[row.trap]:'开发集');
 el('img').src=row.image;
 document.querySelector('figure').style.width='min(100%, '+(row.width/row.height*78)+'vh)';
 el('svg').setAttribute('viewBox','0 0 '+row.width+' '+row.height);
 el('svg').replaceChildren();el('fields').replaceChildren();
 if(el('lines').checked)row.lines.forEach(l=>box(l.box,'line'));
 for(const [key,label] of Object.entries({date:'日期',number:'小票号',paid:'实付'})){
   const a=row.predicted[key],b=row.truth[key];
   if(el('predict').checked)box(a?.box,'predicted');
   if(gold)box(b?.box,'truth');
   const tr=el('fields').insertRow();
   tr.insertCell().textContent=label;
   const cell=tr.insertCell();cell.textContent=a?.raw??'未提取';
   if(gold&&a?.raw!==b?.raw)cell.className='bad';
   tr.insertCell().textContent=gold?(b?.raw??'无可读值'):'已隐藏';
 }
 el('transcript').textContent=row.lines.map(l=>(l.confidence?.toFixed(3)??'—')+'　'+l.text).join('\\n');
}
function change(){el('gold').checked=false;show()}
picker.onchange=change;
el('prev').onclick=()=>{picker.selectedIndex--;change()};
el('next').onclick=()=>{picker.selectedIndex++;change()};
for(const id of ['gold','lines','predict'])el(id).onchange=show;
change();
</script></body></html>`;
await writeFile(join(root,"review.html"),output);
console.log("Local review page ready for",rows.length,"receipts.");
