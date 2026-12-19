// Run the embedded script against a minimal DOM and exercise every control.
const fs=require('node:fs');
const vm=require('node:vm');
const assert=require('node:assert/strict');
const page=fs.readFileSync(process.argv[2]||"analysis.html","utf8");
const text=page.split('id="data" type="application/json">')[1].split('</script>')[0];
const data=JSON.parse(text);
const code=page.split('<script>')[1].split('</script>')[0];
const el={};
for(const row of page.matchAll(/ id="([^"]+)"/g)){
    const k=row[1];
    assert(!el[k],k);
    el[k]={textContent:"",innerHTML:"",value:""};
}
el.data.textContent=text;
const ctx={document:{getElementById:id=>el[id]}};
vm.runInNewContext(code,ctx);
assert.equal(el.study.value,"confirm/go126");
assert.equal(el.pair.value,"release8/revised");
assert.equal(el.op.value,"Reuse");
assert(!page.includes('__CARDS__'));
assert.equal(data.ownership.length,42);
assert.equal(data.steady.length,24);
assert.equal(data.renewal.length,24);
for(const name of ["replication/go126","replication/go127","controls/flat","controls/payload","controls/roothint","controls/deep-empty","controls/deep-fixed","controls/deep-hot","controls/arrival","controls/decay-empty","controls/decay-hot","controls/cold-hot","controls/cold-fixed","controls/cold-empty","controls/schema","controls/capacity-empty","controls/capacity-fixed","controls/capacity-hot","controls/listorder","controls/cleanup","controls/itemcap","controls/route","controls/routejoin","controls/linear","controls/items","controls/signal","controls/listbands","controls/guardparts","controls/slots","controls/screen","controls/decision","accept","accept127","clean127","arena","buffers","stock","stock-shape","stock-key","samecalls","attached","attached-shape","nil-hints","cap-hints","geometry","exchange","mixed","write","concurrent","guarded","rootage","delivery","delivery127","dualDelivery","policy","append","fresh","fresh127","waves","repeat127","sustained","steady","stress","larger","joined","words"]){
    assert(data.studies[name]&&data.studies[name].results.length>0,name);
}
for(const row of data.studies["confirm/go126"].results){
    if(row.op==='Reuse'&&['GroupsWide','TenWide'].includes(row.profile)&&row.base==="release8"&&row.candidate==="revised"){
        assert(el.plot.innerHTML.includes(row.wall_gain.toFixed(2)+'×'));
        assert(page.includes('<strong>'+row.wall_gain.toFixed(2)+'×</strong>'));
    }
}
assert.equal(data.validation.length,300);
for(const shape of new Set(data.validation.map(r=>r.profile)))for(const pair of ["release8/countRows","release8/revised","revised/countRows"]){
    el.seedShape.value=shape;el.seedPair.value=pair;el.seedShape.onchange();
    const output=el.seedRows.innerHTML;
    assert.equal(output.split("<tr>").length,11);
    assert.equal(output.split("<circle ").length,121);
    assert(!/undefined|NaN|Infinity|null/.test(output+el.seedLegend.textContent));
    for(const row of data.validation.filter(r=>r.profile===shape&&r.base+"/"+r.candidate===pair)){
        assert.equal(new Set(row.dots.map(([s,g])=>s)).size,12);
        const gains=row.dots.map(([s,g])=>g).sort((x,y)=>x-y);
        assert.equal(gains[2],row.lo);
        assert.equal(gains[9],row.hi);
        assert(Math.abs((gains[5]+gains[6])/2-row.wall)<.0000011);
        assert(output.includes(row.wall.toFixed(3)+"×"));
    }
}
assert(!page.includes("__FOCUS__"));
for(const r of data.validation.filter(x=>x.profile==="Plan10"&&x.compiler==="1.26.12"&&x.base==="release8"&&x.candidate==="countRows"&&x.op!=="EditWrite")){
 assert(page.includes("<strong>"+r.wall.toFixed(3)+"×</strong>"));
}
assert.equal(data.cold.length,162);
assert.equal(data.events.length,108);
for(const shape of new Set(data.cold.map(r=>r.profile)))for(const op of ["Encode","ReuseEdit"])for(const history of ["fresh-append","append-account"]){
 el.hintHistory.value=history;
 el.coldShape.value=shape;el.coldOp.value=op;el.coldOp.onchange();
 assert.equal(el.coldRows.innerHTML.split("<tr>").length,4);
 assert.equal(el.attemptRows.innerHTML.split("<tr>").length,4);
 assert(!/NaN|undefined|Infinity|null/.test(el.attemptRows.innerHTML+el.coldRows.innerHTML));
 for(const row of data.cold.filter(x=>x.profile===shape&&x.op===op)){
  assert(el.coldRows.innerHTML.includes(row.wall.toFixed(3)+"×"));
  assert(el.coldRows.innerHTML.includes(row.lo.toFixed(3)+"–"+row.hi.toFixed(3)));
 }
 for(const row of data.events.filter(x=>x.profile===shape&&x.op===op&&x.history===history)){
  assert.equal(row.count,19200);
  assert(el.attemptRows.innerHTML.includes(row.retries+" / "+row.count));
  assert(el.attemptRows.innerHTML.includes((row.failed_capacity/row.count).toFixed(1)));
 }
}
assert.equal(data.shared.length,240);
for(const shape of ["Service0","Service10","Service20Wide","TenRPCWide"])for(const mode of ["empty","hot"])for(const pair of ["append8/combined","append8/emptyOnly","emptyOnly/combined"]){
 el.sharedProfile.value=shape;el.sharedMode.value=mode;el.sharedPair.value=pair;el.sharedPair.onchange();
 const html=el.sharedRows.innerHTML;
 assert.equal(html.split("<tr>").length,11);
 assert(!/NaN|undefined|Infinity|null/.test(html));
 const subset=data.shared.filter(r=>r.profile===shape&&r.base+"/"+r.candidate===pair&&r.mode===mode);
 assert.equal(subset.length,10);
 for(const r of subset){
  assert(html.includes(r.wall.toFixed(3)+"×"));
  assert(html.includes(r.lo.toFixed(3)+"–"+r.hi.toFixed(3)));
  assert(html.includes(r.faster+" / 12"));
  assert(html.includes(r.cpu.toFixed(3)+"×"));
 }
}
assert.equal(data.flow.length,144);
assert.equal(data.order.length,72);
assert.equal(data.orderEvents.length,24);
for(const shape of ["Plan10","PlanWide","NestedVar","NestedWide"]){
 el.arrivalShape.value=shape;el.arrivalShape.onchange();
 const r=el.arrivalRows.innerHTML;
 assert.equal(r.split("<tr>").length,4);
 assert(!/NaN|undefined|Infinity|null/.test(r));
 for(const m of data.order.filter(x=>x.profile.startsWith(shape))){
   if(m.candidate==="combined"&&m.op==="Encode"||m.candidate==="emptyOnly"&&m.op==="Reuse")continue;
   assert(r.includes(m.wall.toFixed(3)+"×"));
 }
}
assert.equal(data.archetypes.length,2048);
for(const choice of new Set(data.archetypes.map(x=>x.base+"/"+x.candidate)))for(const go of ["go126","go127"]){
 for(const action of ["AppendObject","EncodeObject","DecodeObject","DecodeReuse"]){
  el.archPair.value=choice;el.archGo.value=go;el.archOp.value=action;el.archOp.onchange();
  const r=el.archRows.innerHTML;
  assert.equal(r.split("<tr>").length,17);
  assert(r.includes("等条数估算")&&r.includes("NestedContainersAndSets"));
  assert(!/NaN|undefined|Infinity|null/.test(r));
  for(const x of data.archetypes.filter(x=>x.go===go&&x.op===action&&x.base+"/"+x.candidate===choice)){
   assert(r.includes(x.gain.toFixed(3)+"×"));
   assert(r.includes(x.low3.toFixed(3)+"–"+x.high3.toFixed(3)));
  }
 }
}
assert.equal(data.writer.length,162);
for(const shape of new Set(data.writer.map(r=>r.profile)))for(const op of ["Encode","ReuseEdit"]){
 el.writeShape.value=shape;el.writeOp.value=op;el.writeOp.onchange();
 const result=el.writeRows.innerHTML;
 assert.equal(result.split("<tr>").length,4);
 assert.equal(el.writeCost.innerHTML.split("<tr>").length,4);
 assert(!/NaN|undefined|Infinity|null/.test(result+el.writeCost.innerHTML));
 const rows=data.writer.filter(r=>r.profile===shape&&r.op===op);
 assert.equal(rows.length,9);
 for(const row of rows){
  assert(result.includes(row.wall.toFixed(3)+"×"));
  assert(result.includes(row.lo.toFixed(3)+"–"+row.hi.toFixed(3)));
  assert(el.writeCost.innerHTML.includes(row.candidate_B.toFixed(0)+"</td>"));
 }
}
for(const shape of ["Plan10","GroupsWide","TenWide","OneI32Wide","GroupsFront","TenFront"])for(const op of ["Reuse","ReuseEdit"]){
 el.viewShape.value=shape;el.viewOp.value=op;el.viewShape.onchange();
 const result=el.viewRows.innerHTML;
 assert.equal(result.split("<tr>").length,5);
 assert(!/NaN|undefined|Infinity|null/.test(result+el.viewText.textContent));
 const rows=data.studies["controls/schema"].results.filter(r=>r.profile.startsWith(shape)&&r.op===op&&["release8","countRows"].includes(r.base));
 assert.equal(rows.length,16);
 for(const row of rows){
  assert(result.includes(row.wall_gain.toFixed(3)+"×"));
  assert(result.includes(row.wall_low.toFixed(3)+"–"+row.wall_high.toFixed(3)));
 }
}
assert.equal(data.review.length,408);
for(const family of ["Groups","Ten","OneI32","Plus20"])for(const op of ["Reuse","ReuseEdit"]){
  el.fieldShape.value=family;el.fieldOp.value=op;el.fieldOp.onchange();
  const output=el.fieldRows.innerHTML;
  assert.equal(output.split("<tr>").length,9);
  assert(!/undefined|NaN|Infinity|null/.test(output));
  for(const [study,suffix,alias] of [["signal","Extra","peekRows"],["demand","Tail","countRows"],["demand","Front","scaledRows"]]){
    const row=data.studies["controls/"+study].results.find(r=>r.profile===family+suffix&&r.op===op&&r.base==="revised"&&r.candidate===alias);
    assert(output.includes(row.wall_gain.toFixed(2)+"×"));
  }
}
for(const family of ['mix','order','deep','short','groups'])for(const op of ['Reuse','ReuseEdit']){
  el.guardShape.value=family;el.guardOp.value=op;el.guardOp.onchange();
  const targets=vm.runInNewContext('guardCases["'+family+'"]',ctx);
  assert.equal(el.guardRows.innerHTML.split("<tr>").length,targets.length*2+1);
  for(const k of targets){
    for(const row of data.review.filter(r=>r.profile===k&&r.op===op)){
      assert(el.guardRows.innerHTML.includes(row.gain.toFixed(2)+'×'));
    }
  }
  assert(!/undefined|NaN|Infinity|null/.test(el.guardRows.innerHTML));
}
for(const row of data.ownership){
    el.family.value=row.family;el.cycle.value=row.op;el.cycle.onchange();
    const extra=data.steady.find(r=>r.profile===row.profile&&r.op===row.op);
    if(extra){
        assert(el.ownership.innerHTML.includes(extra.gain.toFixed(2)+'×'));
        assert(el.ownership.innerHTML.includes(extra.reuse_input_pct.toFixed(1)+'%'));
    }
    assert(el.ownership.innerHTML.includes(row.gain.toFixed(2)+'×'));
    assert(el.ownership.innerHTML.includes(row.reuse_input_pct.toFixed(1)+'%'));
    assert.equal(el.ownership.innerHTML.split('<tr>').length,row.family==='Fleet'?6:9);
    assert(!/undefined|NaN|Infinity|null/.test(el.ownership.innerHTML));
}
for(const row of data.renewal.filter(x=>x.phase==='renew')){
    el.renewalKind.value=row.profile;el.renewalKind.onchange();
    for(const key of ['p50_ns','p95_ns','p99_ns']) assert(el.phase.innerHTML.includes((row[key]/1000).toFixed(2)));
    assert(!/undefined|NaN|Infinity|null/.test(el.phase.innerHTML));
}
assert.equal(el.held.innerHTML.split('<tr>').length,6);
assert(el.cadence.textContent.includes('候选 无'));
for(const row of data.memory.filter(r=>r.version==='accepted'&&r.case!=='control')){
    assert(el.held.innerHTML.includes((row.after_1_B/1024).toFixed(1)));
}
console.log('Verified candidate, 42 ownership rows, 5 retention scenarios and 6 renewal comparisons.');
assert.equal(data.volume.length,20);
for(const row of data.studies.geometry.results){
    el.shape.value=row.profile.replace(/(Even|Varied|Wide|Skew)$/,"");
    el.shapeOp.value=row.op;
    el.shapeOp.onchange();
    assert(el.shapeRows.innerHTML.includes(row.wall_gain.toFixed(2)+'×'));
    assert.equal(el.shapeRows.innerHTML.split('<tr>').length,5);
    assert(!/undefined|NaN|Infinity|null/.test(el.shapeRows.innerHTML));
}
let sanity=0;
for(const [key,rows] of Object.entries(data.stability)){
    const pieces=key.split("/");
    const [a,b,op]=pieces.splice(-3);
    const study=pieces.join("/");
    el.study.value=study;el.study.onchange();el.pair.value=a+"/"+b;el.op.value=op;el.op.onchange();
    assert(!el.checks.hidden);
    assert(!/undefined|NaN|Infinity|null/.test(el.strength.innerHTML));
    assert.equal(el.strength.innerHTML.split('<tr>').length,rows.length+1);
    for(const r of rows){
        assert(el.strength.innerHTML.includes(r.profile));
        assert(el.strength.innerHTML.includes(r.total_gain.toFixed(2)+'×'));
        sanity++;
    }
}
console.log('Checked',sanity,'comparisons across input seeds and collection windows.');
let count=0;
for(const [key,study] of Object.entries(data.studies)){
    el.study.value=key;el.study.onchange();
    for(const row of study.results){
        el.pair.value=row.base+'/'+row.candidate;
        el.op.value=row.op;
        for(const field of ['wall_gain','gain','gc_gain','p99_gain']){
            if(row[field]==null)continue;
            el.metric.value=field;
            el.metric.onchange();
            for(const k of ['plot','numbers']){
                assert(el[k].innerHTML.includes(row.profile),key);
                assert(!/undefined|NaN|Infinity|null/.test(el[k].innerHTML),key);
            }
            assert(el.plot.innerHTML.includes(row[field].toFixed(2)+'×'));
            count++;
        }
    }
}
for(const label of new Set(data.budget.map(r=>r.profile))){
    el.mix.value=label;el.mix.onchange();
    assert(!/NaN|undefined|null|Infinity/.test(el.budget.innerHTML));
    const sample=data.budget.find(r=>r.profile===label&&r.operation==='Build');
    assert(el.budget.innerHTML.includes(sample.ns.toFixed(1)+' ns'));
}
console.log('Checked',count,'result/metric combinations plus all budget profiles.');

let modeled=0;
for (const r of data.impact){
    el.mixImpact.value=r.profile;el.opImpact.value=r.op;el.subset.value=r.subset;
    for (const k of ['gain_2','gain_5','gain_10','gain_20','ideal']){
        el.factor.value=k;el.factor.onchange();
        assert(el.estimate.innerHTML.includes(r[k].toFixed(2)+'×'));
        assert(!/NaN|undefined|Infinity/.test(el.share.innerHTML+el.estimate.innerHTML));
        modeled++;
    }
}
console.log('Checked',modeled,'sensitivity estimates.');

assert.equal(data.spikes.length,60);
for(const row of data.spikes){
    el.spikeKind.value=row.normal_size+"/"+row.period;el.spikeKind.onchange();
    assert.equal(el.spikeRows.innerHTML.split('<tr>').length,5);
    assert(el.spikeRows.innerHTML.includes(row.allocated_B.toFixed(1)));
    assert(el.spikeRows.innerHTML.includes((row.ending_arena/1024).toFixed(1)));
    assert(!/undefined|NaN|Infinity|null/.test(el.spikeRows.innerHTML));
}
assert.equal(data.advice.length,56);
for(const row of data.advice){
    el.adviceKind.value=row.profile;el.space.value=String(row.scratch);el.space.onchange();
    assert.equal(el.adviceRows.innerHTML.split('<tr>').length,5);
    assert(el.adviceRows.innerHTML.includes(row.retry_pct.toFixed(1)+'%'));
    assert(el.adviceRows.innerHTML.includes(row.unused_new_cap_B.toFixed(1)));
    assert(!/undefined|NaN|Infinity|null/.test(el.adviceRows.innerHTML));
}
console.log("Checked 15 spike patterns and 14 output capacity cases.");

assert.equal(data.lifetime.length,24);
for(const row of data.lifetime){
    el.targetMode.value=row.study;el.targetMode.onchange();
    el.targetOp.value=row.op;el.targetOp.onchange();
    assert.equal(el.targetRows.innerHTML.split('<tr>').length,7);
    assert(el.targetRows.innerHTML.includes(row.alternate_gain.toFixed(2)+'×'));
    assert(el.targetRows.innerHTML.includes(row.full_change_gain.toFixed(2)+'×'));
    assert(!/undefined|NaN|Infinity|null/.test(el.targetRows.innerHTML));
}
assert.equal(data.horizon.length,24);
assert.deepEqual([...new Set(data.horizon.map(r=>r.toolchain))],["1.26.12","1.27.5"]);
for(const row of data.horizon){
    el.spanGo.value=row.toolchain;el.spanGo.onchange();
    el.spanOp.value=row.op;el.spanOp.onchange();
    assert.equal(el.spanRows.innerHTML.split('<tr>').length,5);
    assert(el.spanRows.innerHTML.includes(row.long_gain.toFixed(2)+'×'));
    assert(el.spanRows.innerHTML.includes(row.long_over_brief.toFixed(2)));
    assert(!/undefined|NaN|Infinity|null/.test(el.spanRows.innerHTML));
}
console.log("Checked 12 crossover comparisons.");
