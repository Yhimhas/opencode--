// Offline scoring: no OCR calls, no blind labels, no raw text in the public report.
import assert from "node:assert/strict";
import { readFile, writeFile } from "node:fs/promises";
import { join, resolve } from "node:path";
import { hash, loadCases, root, splits, verifySeal } from "./collect.mjs";
import { evaluate, summarize } from "../eval-ocr.mjs";

const keys = ["date", "number", "paid"];
const compact = s => s.normalize("NFKC").replace(/\s/gu, "");

// Diagnostic only. Never use this test to supply a value to the business flow.
export function evidence(target, lines) {
  const [x,y,w,h] = target.box;
  const raw = compact(target.raw);
  return lines.some(({text,box:[a,b,u,v]}) => {
    const dx = Math.max(0,Math.min(x+w,a+u)-Math.max(x,a));
    const dy = Math.max(0,Math.min(y+h,b+v)-Math.max(y,b));
    if (dx*dy < w*h/2) return false;
    const t = compact(text);
    const pos = t.indexOf(raw);
    if (pos < 0) return false;
    // Do not accept an amount as the suffix of another number.
    return !/[A-Za-z0-9.]/.test(t[pos-1] ?? "") &&
      !/[A-Za-z0-9.]/.test(t[pos+raw.length] ?? "");
  });
}

export function measure(sample, response) {
  const value = evaluate(sample, response);
  const out = {id:sample.id, layout:sample.layout, trap:sample.trap, must_review:sample.must_review,
    failure:value.failure, fields:{}, cer:sample.trap ? null : value.cer, wer:sample.trap ? null : value.wer};
  for(const key of keys) {
    const expected = sample.fields[key];
    const score = value.fields[key];
    if (!expected) {
      out.fields[key] = {absent:true,correctly_empty:score.correctly_empty};
    } else {
      out.fields[key] = { emitted:!!response.fields?.[key], raw_hit:evidence(expected,response.lines??[]),
        exact:score.exact, iou:score.iou, located:score.located, joint:score.joint, detection_iou:score.detection_iou };
    }
  }
  return out;
}

export function aggregate(rows) {
  const summary = summarize(rows);
  const count = scores => ({
    raw_hits:scores.filter(s=>s.raw_hit).length,
    emitted:scores.filter(s=>s.emitted).length,
    wrong:scores.filter(s=>s.emitted && !s.exact).length,
  });
  Object.assign(summary.fields,count(rows.flatMap(r=>Object.values(r.fields))));
  for (const key of keys) Object.assign(summary.by_field[key],count(rows.map(r=>r.fields[key])));
  const complete = rows.filter(r=>keys.every(k=>!r.fields[k].absent));
  summary.all_readable = complete.length;
  summary.all_raw_hits = complete.filter(r=>keys.every(k=>r.fields[k].raw_hit)).length;
  summary.all_exact = complete.filter(r=>keys.every(k=>r.fields[k].exact)).length;
  const elapsed = rows.map(r=>r.ms).sort((a,b)=>a-b);
  summary.ocr_http_p95_ms = elapsed[Math.ceil(rows.length*0.95)-1];
  return summary;
}

async function main(){
  const frozen=await verifySeal();
  // Week 1 used receipt-v2. Freeze its original sources independently of the live mapper.
  const original = await readFile(resolve(import.meta.dirname,"../../eval/week1/baseline.json"));
  assert.equal(hash(original),"921a5ab880f7faf721ccee664ed71aedd7a0f602b1dd6bce2c223b85c8c38731");
  const cfg=JSON.parse(original).config;
  const result={version:frozen.version,config:cfg, iou_threshold:0.5, evidence_coverage:0.5, blind_evaluated:false};
  const unique = new Set();
  for (const split of splits) {
    const cases=await loadCases(split);
    const measured=[];
    for (const sample of cases) {
      assert.ok(!unique.has(sample.serial_sha256));
      unique.add(sample.serial_sha256);
      const buf=await readFile(join(root,"cache",split,sample.id+".json"));
      const snap=JSON.parse(buf);
      assert.equal(snap.image,sample.sha256);
      assert.deepEqual(snap.config,cfg);
      if (!snap.response.failure) assert.equal(snap.response.version,cfg.version);
      const row=measure(sample,snap.response);
      measured.push({...row,ms:snap.ms,response_sha256:hash(buf)});
    }
    const summary=aggregate(measured);
    const by_group={};
    const prop=split==="dev"?"layout":"trap";
    for (const [key,rows] of Object.entries(Object.groupBy(measured,r=>r[prop]))) {
      const g=aggregate(rows);
      by_group[key]={tickets:g.total,raw_hits:g.fields.raw_hits,expected:g.fields.total,
        exact:g.fields.exact, joint:g.fields.joint, absent:g.fields.expected_empty,correctly_empty:g.fields.correctly_empty};
    }
    result[split]={summary,by_group,cases:measured};
    console.log(split,summary,by_group);
  }
  const path = resolve(import.meta.dirname,"../../eval/week1/baseline.json");
  const data=JSON.stringify(result,null,2)+"\n";
  if (process.argv.includes("--check")) assert.equal(await readFile(path,"utf8"),data);
  else await writeFile(path,data);
}
if (import.meta.main) await main();
