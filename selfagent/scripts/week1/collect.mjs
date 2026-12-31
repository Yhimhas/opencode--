// Deliberately no path option: this command cannot run on the sealed split.
import { createHash } from "node:crypto";
import { readFile, writeFile, mkdir, access } from "node:fs/promises";
import { join, resolve } from "node:path";
import assert from "node:assert/strict";
import { recognize } from "../eval-ocr.mjs";

export const root = resolve(import.meta.dirname, "../../eval/private/csig-v1");
export const hash = buffer => createHash("sha256").update(buffer).digest("hex");
export const splits = ["dev", "trap"];
export async function verifySeal() {
  const expected = JSON.parse(await readFile(resolve(import.meta.dirname, "../../eval/week1/freeze.json")));
  assert.deepEqual(JSON.parse(await readFile(join(root, "index.json"))), expected);
  assert.equal(hash(await readFile(join(root,"blind.zip"))),expected.blind_zip_sha256);
  return expected;
}
export async function loadCases(split) {
  assert.ok(splits.includes(split));
  const index = JSON.parse(await readFile(join(root, "index.json")));
  const bytes = await readFile(join(root, split, "cases.json"));
  assert.equal(hash(bytes), index.manifest_sha256[split]);
  const cases = JSON.parse(bytes);
  for (const c of cases) {
    assert.match(c.id, new RegExp("^"+split+"-[A-E]-[0-9]{2}$"));
    assert.equal(c.image,c.id+".png");
    assert.equal(hash(await readFile(join(root,split,c.image))),c.sha256);
  }
  return cases;
}

export async function config(mapping = "receipt-v2") {
  assert.ok(["receipt-v2", "receipt-v3"].includes(mapping));
  const sources = {};
  for (const file of ["worker.py","requirements.txt","server.ts","rapidocr.ts","fields.ts"]) {
    sources[file] = hash(await readFile(resolve(import.meta.dirname,"../../services/ocr",file)));
  }
  return { sources, version:"rapidocr-3.10.1/ppocr-v6-small/ort-1.32.0/"+mapping };
}

async function main(){
  await verifySeal();
  const week2 = process.argv.includes("--week2");
  const cfg = await config(week2 ? "receipt-v3" : "receipt-v2");
  const status = await (await fetch("http://127.0.0.1:3000/healthz", {redirect:"error",signal:AbortSignal.timeout(10000)})).json();
  assert.equal(status.version,cfg.version);
  for(const split of splits){
    const items = await loadCases(split);
    const out = join(root,week2 ? "cache-v3" : "cache",split);
    await mkdir(out,{recursive:true});
    for (const sample of items) {
      const path = join(out,sample.id+".json");
      if (await access(path).then(()=>true,()=>false)) {
        const snapshot=JSON.parse(await readFile(path));
        assert.deepEqual(snapshot.config,cfg);
        assert.equal(snapshot.image,sample.sha256);
        continue;
      }
      const start = performance.now();
      const response = await recognize(join(root,split,sample.image));
      const ms = Math.round(performance.now()-start);
      if (!response.failure) assert.equal(response.version,cfg.version);
      const snapshot = {config:cfg,image:sample.sha256,ms,response};
      await writeFile(path,JSON.stringify(snapshot),{flag:"wx"});
      console.log(sample.id,response.failure ?? "ok",ms+" ms");
    }
  }
}
if (import.meta.main) await main();
