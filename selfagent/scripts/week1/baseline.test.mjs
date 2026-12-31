import test from "node:test";
import assert from "node:assert/strict";
import { candidate } from "./compare.mjs";
import { evidence } from "./score.mjs";
import { loadCases } from "./collect.mjs";
import { evaluate, summarize } from "../eval-ocr.mjs";

const line = (text,y=0,x=0) => ({text,box:[x,y,80,22]});

test("identical total at a different location does not count", () => {
  const target = {raw:"17.00",box:[30,0,50,22]};
  assert.equal(evidence(target,[line("应收：17.00",40)]),false);
  assert.equal(evidence(target,[line("实收：117.00")]),false);
  assert.equal(evidence(target,[line("实收：17.00")]),true);
});
test("no blind evaluation path", async () => {
  await assert.rejects(loadCases("blind"));
  await assert.rejects(loadCases("../blind"));
});
test("no denominator invented for damaged text", () => {
  const sample={id:"test",fields:{date:null,paid:null,number:null},lines:[]};
  const row=evaluate(sample,{lines:[line("实收")],fields:{}});
  assert.equal(summarize([row]).cer.rate,null);
});
test("offline mapping retains original values including O/0",()=>{
  const values = candidate([line("小票号：P0S0123"),line("时间：",30),line("2022.3.1",30,100),
    line("实付款：",60),line("59.60",60,100)]);
  assert.deepEqual(values,{number:"P0S0123",date:"2022.3.1",paid:"59.60"});
});
test("change, missing payment, ambiguity and missing digit prevent inferred payments",()=>{
  for(const data of [["应收:50.00"], ["实收:50.00","找零:1.00"], ["实收:50.00"], ["实收:50.0","回找:0.00"],
    ["实付:50.00","实付:50.00"],["实付:50.00","实收:50.00"]]) {
    assert.equal(candidate(data.map((x,i)=>line(x,i*30))).paid,undefined);
  }
  assert.equal(candidate([line("实收人民币:50.00"),line("找零:0.00",30)]).paid,"50.00");
});
