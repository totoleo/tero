"""Bound visits to old rows without holding their storage across InitDefault."""
import argparse,os,shutil,subprocess
from pathlib import Path
from summary import need,write
from rightsize import sub
import schema_effect

lab=Path(__file__).resolve().parent
versions=['release8','revised','countRows','rootHint']
seeds=[921217,943409,965983,988003]

def prototype(repo):
    c=repo/'internal/jit/codec'
    r=c/'dec_reuse.go'
    f=c/'dec_reuse_leaf_rows.go'
    m=c/'dec_reuse_rows.go'
    src=sub(r.read_text(),'import (','import (\n "encoding/binary"')
    src=sub(src,'"github.com/cloudwego/frugal/internal/opts"',
        '"github.com/cloudwego/frugal/internal/defs"\n "github.com/cloudwego/frugal/internal/opts"')
    src=sub(src,'type reusePlan struct {','type reusePlan struct {\n rootHeader uint32')
    src=sub(src,'prog.reusePlan.Store(plan)','plan=withRootHeader(plan)\n prog.reusePlan.Store(plan)')
    src=sub(src,'renewGroup        uint8','rowLimit uint16\n renewGroup uint8')
    call='harvestAndZeroRoot(plan, data, stash, len(buf))'
    src=sub(src,call,'''if plan.rootHeader!=0{stash.rowLimit=previewRoot(plan,buf)}
        '''+call+'''
        stash.rowLimit=0''')
    src=sub(src,'if int(e.wireSize) > 2*inputSize {','if s.rowLimit==0 && int(e.wireSize) > 2*inputSize {')
    src=sub(src,'if visits >= maxStashSlices ||','if (stash.rowLimit!=0 && visits>=int(stash.rowLimit)) || visits >= maxStashSlices ||')
    src=sub(src,'for i := range plan.fields {','''for i := range plan.fields {
        if i==1 && depth==0{stash.rowLimit=0}''')
    r.write_text(src+'\n'+(lab/'cases/root_hint.go.txt').read_text())
    f.write_text(sub(f.read_text(),'for _, row := range m {','''visits:=0
    for _, row := range m {
        if s.rowLimit!=0 && visits>=int(s.rowLimit){break}
        visits++'''))
    m.write_text(sub(m.read_text(),'for _, ch := range children {','''visit:=children
    if r.next.next==nil && s.rowLimit!=0 && len(visit)>int(s.rowLimit){visit=visit[:s.rowLimit]}
    for _, ch := range visit {'''))
    shutil.copyfile(lab/'extra/root_hint_test.go',c/'reuse_root_hint_test.go')
    subprocess.run(['gofmt','-w',r,f,m],check=True)

def prepare(d):
    from snapshot import files,digest
    from harness import inputs
    proof=schema_effect.prepare(d)
    del proof['scalarRows']
    shutil.copytree(d/'revised',d/'rootHint')
    prototype(d/'rootHint')
    tree=files(d/'rootHint')
    library={k:v for k,v in tree.items() if not k.startswith(('docs/','tests/'))}
    proof['rootHint']=dict(library=digest(library),complete=digest(tree),harness=digest(inputs(tree)))
    need(len({v['harness'] for v in proof.values()})==1,'unequal harness')
    need(len({v['library'] for v in proof.values()})==4,'wrong libraries')
    return proof

def inspect(d,folder,plan):
    cmd=['go','test','-mod=readonly','-count=1','-gcflags=all=-d=checkptr=2','-v',
            '-run','^TestReuse(RootPeek|Rows|Leaf)','./internal/jit/codec']
    log=folder/'checkptr.log'
    with log.open('w') as out:
        p=subprocess.run(cmd,cwd=d/'rootHint',stdout=out,stderr=subprocess.STDOUT)
    if p.returncode:print(log.read_text()[-2300:],flush=True)
    p.check_returncode()
    schema_effect.inspect(d,folder,plan,versions)
    if plan['smoke']:return
    import sys
    for tag,command in [('continuous',['states.py','--checkptr']),('boundary',['boundary.py'])]:
        if not (folder/tag).exists():
            subprocess.run([sys.executable,'-B',lab/command[0],*command[1:],d/tag,d/'release8',d/'rootHint'],check=True)
            shutil.copytree(d/tag,folder/tag)

def pairs(folder):
    import json,boundary,states
    for log in ['checkptr.log','rootHint-unit.log']:
        text=(folder/log).read_text()
        need('--- PASS: TestReuseRootPeek ' in text and 'FAIL' not in text,folder/log)
    smoke=json.loads((folder/'plan.json').read_text())['smoke']
    if not smoke:
        for tag,fn in [('continuous',states.result),('boundary',boundary.result)]:
            base=folder/tag
            need(fn(base/'release8.log')==fn(base/'rootHint.log'),tag)
    matched=schema_effect.pairs(folder,versions,seeds)
    need(len(matched)==(1 if smoke else 24),folder)
    return matched

if __name__=='__main__':
    from guard_parts import bench
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('out',type=Path)
    parser.add_argument('--cpu',type=int,default=min(os.sched_getaffinity(0)))
    parser.add_argument('--smoke',action='store_true')
    parser.add_argument('--resume',action='store_true')
    parser.add_argument('--check-only',action='store_true')
    a=parser.parse_args()
    if a.cpu not in os.sched_getaffinity(0):parser.error('invalid CPU')
    if not a.check_only:
        bench(a.out.resolve(),a.cpu,a.smoke,a.resume,versions=versions,seeds=seeds,
              shapes=schema_effect.shapes,smoke_count=4,config=schema_effect.config,
              prepare=prepare,inspect=inspect,scale=3)
    matched=pairs(a.out)
    write(a.out/'matches.csv',matched)
    print('PASS',len(matched),'sets of identical incoming streams, capped header search')
