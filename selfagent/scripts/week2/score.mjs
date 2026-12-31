// Reuse the frozen OCR evidence and call the online Go rules without a second reader.
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { readFile, writeFile } from "node:fs/promises";
import { join, resolve } from "node:path";
import { config, hash, loadCases, root, splits, verifySeal } from "../week1/collect.mjs";
import { aggregate, measure } from "../week1/score.mjs";

const project = resolve(import.meta.dirname,"../..");
const frozen = await verifySeal();
const cfg = await config("receipt-v3");
const baseline = JSON.parse(await readFile(join(project,"eval/week1/baseline.json")));
const report = { dataset:frozen.version, group:"A", config:cfg, iou_threshold:0.5,
  blind_evaluated:false, vlm_calls:0, auto_release:null };
const batches = [];
for (const split of splits) {
  const rows = [];
  for(const sample of await loadCases(split)) {
    const file = sample.id+".json";
    const buf = await readFile(join(root,"cache-v3",split,file));
    const {image,config:source,response,ms} = JSON.parse(buf);
    assert.equal(image,sample.sha256);
    assert.deepEqual(source,cfg);
    if (!response.failure) assert.equal(response.version,cfg.version);
    const old = await readFile(join(root,"cache",split,file));
    const prev = baseline[split].cases.find(r=>r.id===sample.id);
    assert.equal(hash(old),prev.response_sha256);
    const sameLines = JSON.stringify(JSON.parse(old).response.lines)===JSON.stringify(response.lines);
    const row = {...measure(sample,response), ms, response_sha256:hash(buf), same_lines:sameLines};
    rows.push(row);
    batches.push({row,response});
  }
  report[split] = {summary:aggregate(rows),cases:rows};
}
const output = JSON.parse(execFileSync("go",["run","./cmd/ocrcheck"],{
  cwd:project,windowsHide:true,input:JSON.stringify(batches.map(b=>b.response)),encoding:"utf8",
}));
assert.equal(output.issues.length,batches.length);
report.rules = output.rules;
batches.forEach(({row},i)=>{row.rule_issues=output.issues[i]});
for (const split of splits) {
  const {summary:g,cases:rows}=report[split];
  g.same_lines=rows.filter(r=>r.same_lines).length;
  g.rule_issues=Object.fromEntries(Object.entries(Object.groupBy(rows.flatMap(r=>r.rule_issues),s=>s))
    .map(([key,values])=>[key,values.length]));
  console.log(split,g.fields,g.all_exact,g.same_lines,g.ocr_http_p95_ms,g.rule_issues);
}
const path=join(project,"eval/week2/ocr.json");
const data=JSON.stringify(report,null,2)+"\n";
if (process.argv.includes("--check")) assert.equal(await readFile(path,"utf8"),data);
else await writeFile(path,data,{flag:"wx"});
