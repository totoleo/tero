// Validate the form offline, optionally against the example written by actual Go workers.
const fs=require("node:fs"),vm=require("node:vm"),assert=require("node:assert/strict");
const path=require("node:path"),zlib=require("node:zlib");
const source=fs.readFileSync(path.join(__dirname,"recipe.html"),"utf8"),fields={},inputs=[];
for(const m of source.matchAll(/<(\w+)[^>]*?\sid="([^"]+)"[^>]*>/g)){
  const id=m[2];assert(!fields[id],id);
  fields[id]={value:"",textContent:"",parentElement:{textContent:id},setAttribute(k,v){this[k]=v;}};
  if(["select","input"].includes(m[1]))inputs.push(fields[id]);
}
fields.services.textContent=source.split('id="services">')[1].split("</script>")[0];
const ctx={document:{getElementById:k=>fields[k],querySelectorAll:()=>inputs}};
const script=source.split("<script>")[1].split("</script>")[0];
vm.runInNewContext(script,ctx);
const real=x=>JSON.parse(JSON.stringify(x));
const demo=real(ctx.calculate());
for(const mode of ["original","reverse","shuffle"]){
 fields.rowOrder.value=mode;
 const v=ctx.render();
 assert.equal(fields.cmd.value.split(" --row-order "+mode).length,3);
 assert(v.notes.some(x=>x.includes("服务和类型")));
}
ctx.preset("example");
assert.deepEqual(demo.a,{Gateway:816,Feed:448,Batch:176,Nested:160});
assert.deepEqual(demo.sh,{ShortI32:80,GroupedMaps:48,TenLists:32});
assert.deepEqual(demo.policies.map(p=>p[1]),[0,800,1600,160,80,1440]);
assert.equal(demo.evolved,160);
assert.equal(demo.extraBytes,0);
assert(!demo.flags.includes("--list-run"));
for(const [value,changes] of [["0",null],["1",208],["8",26],["64",4]]){
 fields.listRun.value=value;
 const sample=ctx.render();
 assert(sample.cfg.includes("--list-run "+value)&&sample.flags.includes("--list-run "+value));
 if(changes)assert(sample.notes.join(" ").includes("切换 "+changes+" 次"));
}
fields.listRun.value="bad";
assert.equal(ctx.render(),null);
ctx.preset("example");
for(const k of ["pad","front","tail"]){
 fields.unknown.value=k;
 const sample=ctx.render();
 assert.equal(sample.padded,80);
 assert.equal(sample.marked,k==="pad"?0:160);
 assert.equal(sample.extraBytes,80*16391+sample.marked*7);
 assert(sample.flags.includes("--unknown "+k));
 assert(sample.cfg.includes("--unknown "+k));
}
fields.unknown.value="invalid";
assert.equal(ctx.render(),null);
ctx.preset("example");
assert.equal(fields.cmd.value.split(" --smoke").length,2);
assert(fields.cmd.value.includes(demo.flags));
assert(fields.cfg.value.includes(demo.cfg));
assert(demo.flags.includes("--candidate guard"));
assert.equal(fields.cmd.value.split(" --candidate guard").length,3);
for(const selection of ["count","bytes"]){
 fields.targets.value=selection;ctx.render();
 assert.equal(fields.cmd.value.split(" --targets "+selection).length,3);
}
fields.targets.value="invalid";assert.equal(ctx.render(),null);
fields.targets.value="one";
for(const cap of ["0","256","1024","4096","16384"]){
 fields.buffer.value=cap;const view=ctx.render();
 assert.equal(fields.cmd.value.split(" --buffer "+cap).length,3);
 assert(!view.cfg.includes("--buffer"));
 assert(view.notes.some(x=>x.includes("最近八条输出")));
}
fields.buffer.value="-1";assert.equal(ctx.render(),null);
fields.buffer.value="hot";ctx.render();assert(!fields.cmd.value.includes("--buffer"));
for(const v of ["solo","scalar","init","rpc"]){
 fields.schema.value=v;const r=ctx.render();
 assert(r.flags.includes("--schema "+v)&&r.cfg.includes("--schema "+v));
 assert(r.notes.some(x=>x.includes("125 B")));
}
fields.schema.value="invalid";assert.equal(ctx.render(),null);
fields.schema.value="plain";ctx.render();assert(!fields.cmd.value.includes("--schema"));
fields.seedSet.value="12";ctx.render();
assert.equal(fields.cmd.value.match(/--seeds ([0-9,]+)/)[1].split(",").length,12);
fields.seedSet.value="6";assert.equal(ctx.render(),null);
fields.seedSet.value="4";
fields.candidate.value="count";ctx.render();
assert.equal(fields.cmd.value.split(" --candidate count").length,3);
for(const edit of ["width","deep","payload","empty","adaptive"]){
 fields.candidate.value=edit;fields.writer.value="sized";
 const v=ctx.render();
 assert.equal(fields.cmd.value.split(" --candidate "+edit).length,3);
 assert(v.notes.some(x=>x.includes("编码实验")));
 assert.equal(v.notes.some(x=>x.includes("不会访问容量提示")),edit!=="payload");
}
fields.writer.value="both";
for(const change of ["ready","guarded","counted","combined"]){
 fields.candidate.value=change;
 const v=ctx.render();
 assert.equal(fields.cmd.value.split(" --candidate "+change).length,3);
 assert(v.notes.some(x=>x.includes("已包含五项存储修复")));
 assert(!v.notes.some(x=>x.includes("编码实验")));
}
fields.candidate.value="rows";ctx.render();
assert(!fields.cmd.value.includes("--candidate"));
assert.equal(ctx.calculate().cfg,demo.cfg);
ctx.preset("example");
assert(!/https?:|fetch\(|XMLHttpRequest|localStorage|document\.cookie/.test(script));
for(const [key,expected] of Object.entries({fleet:0,plus5:50,example:160,plus20:200})){
  fields[key].onclick();
  assert.equal(ctx.calculate().subset,expected);
  assert.equal(fields[key]["aria-pressed"],"true");
  assert(!fields.error.textContent);
}
for(const [field,val] of [["count","0"],["count","20001"],["feed","1.2"],["evolve","-1"],["burst","1800"],["ten",""],["groups","1000001"],["writer","append && false"],["candidate","guard && false"],["scale","1e120"],["share","0"]]){
  ctx.preset("example");fields[field].value=val;fields[field].oninput();
  assert(fields.error.textContent,field);
  assert(fields.choose.disabled&&fields.result.hidden);
  assert.equal(fields.cmd.value+fields.cfg.value,"");
}
ctx.preset("plus20");for(const key of ["gateway","feed","batch","nested"])fields[key].value="0";
assert.equal(ctx.render(),null);
Object.assign(fields.nested,{value:"1"});fields.count.value="1";
for(const k of ["one","groups","ten"])fields[k].value="1";
const tie=ctx.render();
assert.deepEqual(real(tie.types),{GroupedMaps:1});assert(tie.notes[0].includes("ShortI32"));
for(const k of ["one","groups","ten"])fields[k].value="0";
assert.equal(ctx.render(),null);
ctx.preset("plus5");fields.count.value="1";
assert(ctx.render().notes.join(" ").includes("Nested"));
let state=5501;
const next=n=>{state=state*16807%2147483647;return state%n;};
const sum=row=>Object.values(row).reduce((s,z)=>s+z,0);
for(let j=0;j<300;j++){
  fields.count.value=String(next(20000)+1);
  for(const name of ["gateway","feed","batch","nested","one","groups","ten"])fields[name].value=String(next(1000001));
  fields.unknown.value=["pad","front","tail","none"][j%4];
  fields.listRun.value=["off","0","1","8","64"][j%5];
  fields.rules.value=["all","partial","extremes","targeted","escape"][j%5];
  fields.geometry.value=["even","varied","wide","skew","fixed"][j%5];
  fields.writer.value=["sized","append","both"][j%3];
  fields.keys.value=["phase","churn","alternate","stable","mixed"][j%5];
  fields.share.value=String(next(99)+1);
  fields.workers.value=String(next(2)+1);
  const r=ctx.render();
  const extra=Object.values(real(r.sh)).reduce((n,k)=>n+(k>>1),0);
  assert.equal(r.padded,j%4===3?0:extra);
  assert.equal(r.marked,[1,2].includes(j%4)?r.subset:0);
  assert.equal(sum(r.a),r.n);assert.equal(sum(r.sh),r.subset);assert.equal(sum(r.types),r.n);
  assert(!/undefined|NaN|Infinity/.test(fields.cmd.value+fields.counts.innerHTML+fields.policies.innerHTML));
  assert(r.policies.every(([key,c])=>c>=0&&c<=r.n));
}
if(process.argv[2]){
 const dir=process.argv[2], plan=JSON.parse(fs.readFileSync(path.join(dir,"plan.json"),"utf8"));
 assert.equal(plan.versions,"release8,revised,append8,appendRevised");
 const expected=dict=>Object.fromEntries(Object.entries(dict).map(([k,v])=>[k,v[0]]));
 const possible=new Map(demo.policies.map(([k,n])=>["Trial"+(/^\d/.test(k)?"R":"")+k,n]));
 const seen=new Set();
 for(const file of fs.readdirSync(dir).filter(f=>/\.jsonl(\.gz)?$/.test(f))){
  let content=fs.readFileSync(path.join(dir,file));if(file.endsWith(".gz"))content=zlib.gunzipSync(content);
  const frame=JSON.parse(content.toString().split("\n")[0]);
  assert.deepEqual(expected(frame.info.ByType),demo.types);
  assert.deepEqual(expected(frame.info.ByService),demo.a);
  assert.equal(frame.info.Loan,possible.get(frame.profile));
  assert(!seen.has(frame.profile+"-"+frame.seed));seen.add(frame.profile+"-"+frame.seed);
 }
 assert.equal(seen.size,possible.size*plan.seeds.split(",").length);
 console.log("Verified per-type, service and ownership counts in",seen.size,"Go batches.");
}
console.log("Offline recipe passed four presets, invalid values, rounding ties and 300 randomized configurations.");
const reference=path.join(__dirname,"raw","sustained");
if(fs.existsSync(reference)){
 const seeds=JSON.parse(fs.readFileSync(path.join(reference,"plan.json"),"utf8")).seeds.split(",");
 for(const scenario of ["Fleet","Plus5","Plus20"]){
  const recipe=real(ctx.preset(scenario.toLowerCase()));
  const onlyCounts=x=>Object.fromEntries(Object.entries(x).map(([k,v])=>[k,v[0]]));
  for(const seed of seeds){
   const fname=path.join(reference,scenario+"-"+seed+".jsonl");
   const bytes=fs.existsSync(fname)?fs.readFileSync(fname):zlib.gunzipSync(fs.readFileSync(fname+".gz"));
   const fact=JSON.parse(bytes.toString().split("\n")[0]).info;
   assert.deepEqual(onlyCounts(fact.ByType),recipe.types);
   assert.deepEqual(onlyCounts(fact.ByService),recipe.a);
   assert.equal(fact.Evolved,recipe.evolved);
  }
 }
 console.log("Matched",3*seeds.length,"measured Go batches for Fleet, Plus5 and Plus20.");
}
