// Exploratory development-set comparison only. No routing, repairs or writes to the serving path.
import { readFile, writeFile } from "node:fs/promises";
import { resolve, join } from "node:path";
import assert from "node:assert/strict";
import { hash, root, loadCases, verifySeal } from "./collect.mjs";

function unique(array) {
  return array.length === 1 ? array[0] : undefined;
}

function adjacent([x,y,w,h],[a,b,,d]) {
  return a >= x+0.8*w && Math.min(y+h,b+d)-Math.max(y,b) >= Math.min(h,d)*0.5;
}

export function candidate(lines) {
  const rows = lines.map(l=>({...l, s:l.text.trim().replace(/：/g,":")}));
  function read(label, format) {
    const anchor = unique(rows.filter(l=>label.test(l.s)));
    if (!anchor) return;
    const rest = anchor.s.replace(label,"").trim();
    if (rest) return format.test(rest) ? rest : undefined;
    const other = unique(rows.filter(l=>adjacent(anchor.box,l.box) && format.test(l.s)));
    return other?.s;
  }
  const dateFormat = /^(?:\d{2}|\d{4})[-./]\d{1,2}[-./]\d{1,2}$/;
  const dateLabel = /^(?:交易日期|交易时间|销售时间|日期|时间):*/;
  const date = rows.some(l=>dateLabel.test(l.s)) ? read(dateLabel,dateFormat)
    : unique(rows.filter(l=>dateFormat.test(l.s)))?.s;
  const number = read(/^(?:小票号|流水号|单号):*/, /^[A-Za-z0-9-]{4,40}$/);
  // Never substitute totals for a missing payment or compute it from change.
  const direct = /^(?:实付款|实付金额|实付):*/;
  const received = /^实收(?:人民币|金额)?:*/;
  const change = read(/^(?:回找|找零金额|找零):*/, /^\d+(?:\.\d{1,2})?$/);
  let paid;
  if (rows.filter(l=>direct.test(l.s)||received.test(l.s)).length === 1) {
    if (rows.some(l=>direct.test(l.s))) paid = read(direct,/^\d+\.\d{1,2}$/);
    else if (change && /^0(?:\.0{1,2})?$/.test(change)) paid = read(received,/^\d+\.\d{2}$/);
  }
  return {date, number, paid};
}

async function main(){
  await verifySeal();
  const path = resolve(import.meta.dirname, "../../eval/week1");
  const baseline = JSON.parse(await readFile(join(path,"baseline.json")));
  const samples = await loadCases("dev");
  const rows = [];
  for(const c of samples) {
    const buf = await readFile(join(root,"cache/dev",c.id+".json"));
    const original = baseline.dev.cases.find(s=>s.id===c.id);
    assert.equal(hash(buf),original.response_sha256);
    const values = candidate(JSON.parse(buf).response.lines??[]);
    const scores = {};
    for(const [key,value] of Object.entries(values)) {
      scores[key] = value===undefined ? "missing" : value===c.fields[key].raw ? "exact" : "wrong";
    }
    rows.push({id:c.id,scores});
  }
  const fields = {};
  for (const key of ["date","number","paid"]) {
    const count = status=>rows.filter(r=>r.scores[key]===status).length;
    fields[key]={exact:count("exact"),wrong:count("wrong"),missing:count("missing")};
  }
  const allExact=rows.filter(r=>Object.values(r.scores).every(s=>s==="exact")).length;
  const summary={split:"dev", mode:"exploratory_values_only", total:rows.length, fields, allExact};
  const data=JSON.stringify({...summary, cases:rows},null,2)+"\n";
  const out=join(path,"comparison.json");
  if (process.argv.includes("--check")) assert.equal(await readFile(out,"utf8"),data);
  else await writeFile(out,data);
  console.log(summary);
}
if(import.meta.main) await main();
