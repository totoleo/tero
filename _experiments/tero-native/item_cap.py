"""Compare bounded nested recovery while preserving every struct zero and all pointer ownership checks."""
import argparse, json, os, shutil, subprocess
from pathlib import Path
from summary import need,read
import item_batch,holdout
from rightsize import sub
from run import COST

lab=Path(__file__).resolve().parent
versions=['revised','zeroChildren','exactChildren','enoughChildren']
profiles=['Feed','Fleet','Plan10','Plus20Drift','Plus20Wide','SpreadLong','Short','Long','GroupsWide']
seeds=[272903,284183,291239,310627]
def config():
    return item_batch.config()

def prototype(repo,mode):
    path=repo/'internal/jit/codec/dec_reuse.go'
    raw=path.read_text()
    src=sub(raw,'import (','import (\n "encoding/binary"\n "github.com/cloudwego/frugal/internal/defs"')
    src=sub(src,'type reusePlan struct {','type reusePlan struct {\n itemHeader uint32')
    src=sub(src,'type reuseStash struct {','type reuseStash struct {\n childLimit int')
    src=sub(src,'plan.leafRows = hasLeafRows(plan)','plan.leafRows = hasLeafRows(plan)\n plan.itemHeader=childLimitHeader(plan)')
    src=sub(src,'stash = &d.stash\n','stash = &d.stash\n stash.childLimit=childRequest(plan.itemHeader,buf)\n')
    src=sub(src,'if f.subPlan.hasContainers || stash.totalStructs < maxStashStructs {','''if depth==0 && i==0 && plan.itemHeader!=0 {
        harvestChildList(f.subPlan,s,stash,stash.childLimit)
    } else if f.subPlan.hasContainers || stash.totalStructs < maxStashStructs {''')
    variants={
        'exactChildren':('','n<=0','n--'),
        'zeroChildren':('','false',''),
        'enoughChildren':('maps,slices:=s.totalMaps+n,s.totalSlices+n','s.totalMaps>=maps && s.totalSlices>=slices',''),
    }
    helper=(lab/'cases/item_cap.go.txt').read_text()
    for tag,expr in zip(['PREFIX','SKIP','AFTER'],variants[mode]):helper=sub(helper,tag,expr)
    path.write_text(src+'\n'+helper)
    test=(lab/'extra/item_cap_test.go').read_text()
    bound='len(old)' if mode=='zeroChildren' else '2'
    (path.parent/'reuse_child_limit_test.go').write_text(test.replace('childCollectionLimit',bound))
    subprocess.run(['gofmt','-w',path],check=True)

def prepare(d):
    from snapshot import files,digest
    from harness import inputs
    proof=holdout.restore(d,lab/'row-guard.patch')
    for alias in versions[1:]:
        shutil.copytree(d/'revised',d/alias)
        prototype(d/alias,alias)
        tree=files(d/alias)
        code={k:v for k,v in tree.items() if not k.startswith(('tests/','docs/'))}
        proof[alias]=dict(complete=digest(tree),library=digest(code),harness=digest(inputs(tree)))
    need(len({x['library'] for x in proof.values()})==6,'library inputs')
    need(len({x['harness'] for x in proof.values()})==1,'harness')
    return proof

def larger(file):
    x=sub(file.read_text(),'warm := itemInput(0)','''source:=itemInput(0)
        warm:=append([]byte(nil),source[:8]...)
        warm[7]=24
        for i:=0;i<6;i++{warm=append(warm,source[8:len(source)-12]...)}
        warm=append(warm,source[len(source)-12:]...)''')
    file.write_text(x)

def collision_logs(folder):
    for name in ['release8',*versions]:
        lines=(folder/(name+'-collision.log')).read_text().splitlines()
        need('PASS' in lines and sum(x.startswith('--- PASS: TestListCollision ') for x in lines)==3,name)
        retained=1048576 if name in ('release8','revised') else 0
        for mode,n in [('collision',9),('unknown',9),('over512',1600),('alias',12)]:
            need(lines.count(f'RETENTION {mode} {n} 2 {retained}')==3,(name,mode))

def inspect(d,folder,plan):
    for name in ['release8',*versions]:
        testcase=d/name/'internal/jit/codec/list_collision_test.go'
        shutil.copyfile(lab/'extra/list_collision_test.go',testcase)
        with (folder/(name+'-collision.log')).open('w') as f:
            subprocess.run(['go','test','-mod=readonly','-gcflags=all=-d=checkptr=2','-v','-count=3','-run','^TestListCollision$','./internal/jit/codec'],cwd=d/name,stdout=f,stderr=subprocess.STDOUT,check=True)
        testcase.unlink()
    collision_logs(folder)
    print('PASS equal values, same number of reused pointers, hidden old references by version',flush=True)
    item_batch.inspect(d,folder,plan,['release8',*versions],larger)
    for name in versions[1:]:
        log=folder/(name+'-check.log')
        cmd=['go','test','-mod=readonly','-v','-gcflags=all=-d=checkptr=2','-count=3','-run','^TestReuseChildLimit$','./internal/jit/codec']
        with log.open('w') as f:rc=subprocess.run(cmd,cwd=d/name,stdout=f,stderr=subprocess.STDOUT)
        if rc.returncode:print(log.read_text()[-1500:])
        rc.check_returncode()

def verify(folder):
    p,data=read(folder)
    need(p['versions'].split(',')==versions and p['ops']==['Reuse','ReuseEdit'] and p['config']==config(),folder)
    if not p['smoke']:
        need(p['profiles'].split(',')==profiles and list(map(int,p['seeds'].split(',')))==seeds and
             p['rounds']==6 and p['scale']==6,folder)
    collision_logs(folder)
    base=item_batch.checks(folder/'release8-edges.log')
    for name in versions:
        need(item_batch.checks(folder/(name+'-edges.log'))==base,name)
        if name=='revised':continue
        for suffix,n in [('unit',1),('check',3)]:
            lines=(folder/(name+'-'+suffix+'.log')).read_text().splitlines()
            need('PASS' in lines and sum(s.startswith('--- PASS: TestReuseChildLimit ') for s in lines)==n,name)
    return len(data)

if __name__=='__main__':
    from guard_parts import bench
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('out',type=Path)
    p.add_argument('--cpu',type=int,default=min(os.sched_getaffinity(0)))
    p.add_argument('--smoke',action='store_true')
    p.add_argument('--resume',action='store_true')
    a=p.parse_args()
    if a.cpu not in os.sched_getaffinity(0):p.error('invalid CPU')
    bench(a.out.resolve(),a.cpu,a.smoke,a.resume,versions=versions,shapes=profiles,seeds=seeds,
          config=config,prepare=prepare,inspect=inspect)
    print('PASS bounded inner storage',verify(a.out))
