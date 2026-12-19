"""Try a bounded schema-driven decoder for flat structs with both a string list and a string map."""
import argparse,json,os,re,shutil,subprocess,sys,tempfile
from pathlib import Path
from rightsize import sub
from run import COST
from summary import read,need
import holdout
lab=Path(__file__).resolve().parent
versions=['revised','itemReuse','itemPack','itemSpan']
shapes=['Long','SpreadLong','Short','Feed','Fleet','Plan10','Plus20Drift','GroupsWide']
seeds=[47051,49157,51341,53633]
ops=['Decode','Reuse','ReuseEdit']

def config():
    cfg=holdout.config()
    fixed=json.loads((lab/'bench/binding.json').read_text())['profiles']
    for key in ('Long','Short','SpreadLong','Feed'):cfg['profiles'][key]=fixed[key]
    COST['Plan10']=COST['Plus20']
    COST['Plus20Drift']=COST['Plus20']
    return cfg

def patch(repo,name):
    c=repo/'internal/jit/codec'
    runtime=c/'dec_runtime.go'
    ir=c/'ir.go'
    table=c/'dec_item.go'
    probe=c/'reuse_item_test.go'
    fresh=name!='itemReuse'
    plan=(lab/'cases/item_plan.go.txt').read_text()
    tests=(lab/'extra/item_plan_test.go').read_text()
    test='if len(compiled.slices[0].fields)!=7{t.Fatal("missing list plan")}' if fresh else ''
    probe.write_text(sub(tests,'// CHECK_FRESH',test))
    if name=='itemSpan':plan=sub(plan,'itemSpan       = false','itemSpan       = true')
    table.write_text(plan)
    src=runtime.read_text()
    src=sub(src,'type decProg struct {','type decProg struct {\n item itemPlan')
    src=sub(src,'return &decProg{','return &decProg{\n item:itemProgram(elemType),')
    marker='callInitDefault(prog.topInit, root)\n\t}'
    src=sub(src,marker,marker+'''
    // Reused children enter with their own decoding program. InitDefault,
    // if present, already ran exactly once, even on a speculative miss.
    if stash!=nil&&depth>0&&len(prog.item)>0 {
        if n:=prog.item.try(buf,root,slab,stash,nil);n!=0{return n,nil}
    }''')
    if fresh:
        code=sub(ir.read_text(),'type sliceAllocDesc struct {','type sliceAllocDesc struct {\n fields itemPlan')
        marker='c.compileOne(sp, loopElem, 0)'
        code=sub(code,marker,marker+'''
        // Only inlined bodies starting at the normal struct frame qualify.
        // Keep explicit initializer and deferred decoder exits on the VM.
        if desc.kind==sliceAllocPtrStruct && (c.ir.ins[loop].op==dPush || c.ir.ins[loop].op==dNop){
            c.ir.slices[idx].fields=itemProgram(loopElem.S)
        }''')
        ir.write_text(code)
        marker='elemBase = backingPtr'
        src=sub(src,marker,marker+'''
        // A miss resumes the native loop at the first uncommitted row.
        // The complete pointer array was assigned first, just as in the VM.
        if stash==nil && len(sd.fields)!=0 {
            consumed:=0
            for consumed<cnt{
                n:=sd.fields.try(buf[ctx.IC:],ptrsSlice[consumed],slab,nil,&stringLists)
                if n==0{break}
                ctx.IC+=int64(n)
                consumed++
            }
            if consumed>0{
                cnt-=consumed
                if cnt==0{decodedInGo=true;top.Counter=0}else{elemBase=ptrsSlice[consumed]}
                slabBase = unsafe.Pointer(unsafe.SliceData(slab.buf))
                ctx.SlabPtr = uintptr(slabBase)
                ctx.SlabPos = int64(slab.pos)
                ctx.SlabCap = int64(len(slab.buf))
                syncStrSlabCtx(ctx, slab)
            }
        }''')
    runtime.write_text(src)
    subprocess.run(['gofmt','-w',runtime,table,probe,*([ir] if fresh else [])],check=True)

def prepare(root):
    from snapshot import files,digest
    from harness import inputs
    evidence=holdout.restore(root,lab/'row-guard.patch')
    for name in versions[1:]:
        shutil.copytree(root/'revised',root/name)
        patch(root/name,name)
        tree=files(root/name)
        code={k:v for k,v in tree.items() if not k.startswith(('tests/','docs/'))}
        evidence[name]=dict(complete=digest(tree),library=digest(code),harness=digest(inputs(tree)))
    need(len({v['library'] for v in evidence.values()})==6 and
         len({v['harness'] for v in evidence.values()})==1,'item test sources')
    return evidence

def checks(file):
    lines=file.read_text().splitlines()
    need('PASS' in lines and all(any(x.startswith('--- PASS: '+name+' ') for x in lines) for name in
         ['TestAPIContract_Backend','TestItemEdges']),file)
    records=[x for x in lines if x.startswith('ITEMS ')]
    need(len(records)==4,file)
    for i,line in enumerate(records):
        m=re.fullmatch(r'ITEMS family=(\d) reuse=(\d) success=(\d+) failure=(\d+) hash=[0-9a-f]{64}',line)
        need(m and int(m[1])*2+int(m[2])==i and int(m[3])>=15 and int(m[4])>=5000,line)
    return records

def inspect(d,folder,plan,names=None,adjust=None):
    expected=None
    for name in names or (['revised','itemPack'] if plan['smoke'] else ['release8',*versions]):
        dest=folder/(name+'-edges.log')
        if not dest.exists():
            copy=d/('edge-'+name)
            shutil.copytree(d/name,copy)
            for file in ['states_test.go','item_values_test.go']:
                shutil.copyfile(lab/'extra'/file,copy/'tests'/file)
            if adjust is not None:adjust(copy/'tests/item_values_test.go')
            cmd=['go','test','-mod=readonly','-count=1','-gcflags=all=-d=checkptr=2','-v',
                '-run','^Test(APIContract_Backend|ItemEdges)$','archetypes_test.go','api_contract_test.go',
                'states_test.go','item_values_test.go']
            output=d/dest.name
            with output.open('w') as f:
                p=subprocess.run(cmd,stdout=f,stderr=subprocess.STDOUT,cwd=copy/'tests')
            if p.returncode:print(output.read_text()[-1700:],flush=True)
            p.check_returncode()
            checks(output)
            shutil.copyfile(output,dest)
        lines=checks(dest)
        if expected is None:expected=lines
        need(expected==lines,(name,'different error, consumed length or result',expected,lines))
        print('PASS item values and truncated prefixes',name,flush=True)

def verify(folder):
    p,raw=read(folder)
    need(p['versions'].split(',')==versions and p['config']==config() and p['ops']==ops,folder)
    if not p['smoke']:
        need(p['profiles'].split(',')==shapes and p['rounds']==6 and p['scale']==5 and
             p['seeds']==','.join(map(str,seeds)),folder)
    baseline=checks(folder/'revised-edges.log')
    for name in (['itemPack'] if p['smoke'] else ['release8',*versions]):
        need(checks(folder/(name+'-edges.log'))==baseline,name)
    for name in versions:
        lines=(folder/(name+'-unit.log')).read_text().splitlines()
        need('PASS' in lines and any(x.startswith('--- PASS: TestReuseRowsAlias ') for x in lines),name)
        if name!='revised':
            need(any(x.startswith('--- PASS: TestReuseItemProbe ') for x in lines),name)
    return baseline

if __name__=='__main__':
    from guard_parts import bench
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('out',type=Path)
    p.add_argument('--cpu',type=int,default=min(os.sched_getaffinity(0)))
    p.add_argument('--smoke',action='store_true')
    p.add_argument('--resume',action='store_true')
    a=p.parse_args()
    if a.cpu not in os.sched_getaffinity(0):p.error('invalid CPU')
    bench(a.out.resolve(),a.cpu,a.smoke,a.resume,versions=versions,shapes=shapes,seeds=seeds,
          config=config,prepare=prepare,inspect=inspect,smoke_count=2,scale=5,ops=ops)
    print('PASS matching source, unit and differential checks',verify(a.out))
