"""Apply one independent retention fix after each code review variant."""
from pathlib import Path
import argparse,json,os,shutil,subprocess
from statistics import median
from summary import read,need,write
import holdout,item_batch,item_cap

lab=Path(__file__).resolve().parent
pairs=[('safe8','safeClean'),('revised','guardClean'),('countRows','countClean')]
versions=[v for pair in pairs[:2] for v in pair]
profiles=['Long','SpreadLong','Short','Feed','Fleet','Plan10','Plus20Drift','GroupsWide']
seeds=[533297,556093,574907,599801]
operations=['Reuse','ReuseEdit']

def prepare(d):
    from snapshot import files,digest
    from harness import inputs
    proof=holdout.restore(d,lab/'row-guard.patch')
    def apply(root,patch,*opts):
        subprocess.run(['git','apply','--whitespace=error',*opts,lab/(patch+'.patch')],check=True,cwd=root)
    def capture(root):
        tree=files(root)
        code={k:v for k,v in tree.items() if not k.startswith(('tests/','docs/'))}
        return dict(complete=digest(tree),library=digest(code),harness=digest(inputs(tree)))
    for key,original,patch in [('safe8','release8','safety'),('countRows','accepted','row-count')]:
        shutil.copytree(d/original,d/key)
        apply(d/key,patch)
        proof[key]=capture(d/key)
    for src,dst in pairs:
        root=d/dst
        shutil.copytree(d/src,root)
        apply(root,'list-cleanup')
        snap=capture(root)
        apply(root,'list-cleanup','--reverse')
        need(capture(root)==proof[src],(src,'reverse'))
        apply(root,'list-cleanup')
        need(capture(root)==snap,(dst,'reapply'))
        proof[dst]=snap
    need(len({v['harness'] for v in proof.values()})==1 and
         len({v['library'] for v in proof.values()})==len(proof),'storage evidence')
    return proof

def inspect(d,folder,plan):
    for name in ['release8']+[v for pair in pairs for v in pair]:
        repo=d/name
        log=folder/(name+'-heap.log')
        test=repo/'internal/jit/codec/list_storage_test.go'
        shutil.copyfile(lab/'extra/list_storage_test.go',test)
        regex='^TestRejectedStorageHeap$' if name=='release8' else '^TestRejectedStorage(Heap|Ownership)$|^TestReuseRejectedStringRows$'
        cmd=['go','test','-mod=readonly','-v','-gcflags=all=-d=checkptr=2','-count=1','-run',regex,'./internal/jit/codec']
        with log.open('w') as f:
            proc=subprocess.run(cmd,cwd=repo,stdout=f,stderr=subprocess.STDOUT)
        if proc.returncode:print(log.read_text()[-1200:],flush=True)
        proc.check_returncode()
        test.unlink()
        if not name.endswith('Clean'):continue
        for mod,target in [('root',repo),('tests',repo/'tests')]:
            output=folder/(name+'-'+mod+'.log')
            with output.open('w') as f:
                subprocess.run(['go','test','-mod=readonly','-count=1','./...'],cwd=target,stdout=f,stderr=subprocess.STDOUT,check=True)
        print('PASS full package suites and storage ownership',name,flush=True)
    item_batch.inspect(d,folder,plan,['release8']+[dst for _,dst in pairs],item_cap.larger)

def verify(folder):
    p,data=read(folder)
    need(p['versions'].split(',')==versions and p['ops']==operations and p['config']==item_batch.config(),'list cleanup')
    if not p['smoke']:
        need(p['profiles'].split(',')==profiles and list(map(int,p['seeds'].split(',')))==seeds and
             p['rounds']==6 and p['scale']==5,folder)
    orig=item_batch.checks(folder/'release8-edges.log')
    rows=[]
    for name in ['release8']+[v for pair in pairs for v in pair]:
        lines=(folder/(name+'-heap.log')).read_text().splitlines()
        tests=['TestRejectedStorageHeap']
        if name!='release8':tests.append('TestRejectedStorageOwnership')
        clean=name.endswith('Clean')
        if clean:
            tests.append('TestReuseRejectedStringRows')
            need(item_batch.checks(folder/(name+'-edges.log'))==orig,name)
            for key in ['root','tests']:
                result=(folder/(name+'-'+key+'.log')).read_text().splitlines()
                need(any(x.startswith('ok') for x in result) and not any('FAIL' in x for x in result),(key,name))
        need('PASS' in lines and all(any(x.startswith('--- PASS: '+test+' ') for x in lines)for test in tests),name)
        for n in (1,68):
            b=1<<21
            keep=0 if clean else b
            need(lines.count(f'OLD {b} {n} {keep}')==3,(name,n,'direct reference'))
            need(lines.count(f'OLD 0 {n} 0')==(4 if n==1 else 3),(name,n,'control'))
            samples={}
            for line in lines:
                if line.startswith('LIVE '+str(n)+' '):
                    _,_,i,x,y,d=line.split()
                    need(int(y)-int(x)==int(d),line)
                    samples[int(i)]=int(d)
            need(set(samples)=={0,1,2},name)
            delta=median(samples.values())
            need(abs(delta-keep)<262144,(name,n,delta))
            rows.append(dict(version=name,small_calls=n,reference_bytes=keep,median_delta=delta,
                      min_delta=min(samples.values()),max_delta=max(samples.values())))
    return rows

if __name__=='__main__':
    from guard_parts import bench
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('out',type=Path)
    p.add_argument('--cpu',type=int,default=min(os.sched_getaffinity(0)))
    p.add_argument('--smoke',action='store_true')
    p.add_argument('--resume',action='store_true')
    p.add_argument('--check-only',action='store_true')
    a=p.parse_args()
    if a.cpu not in os.sched_getaffinity(0):p.error('invalid CPU')
    if not a.check_only:
        bench(a.out.resolve(),a.cpu,a.smoke,a.resume,versions=versions,shapes=profiles,seeds=seeds,
              config=item_batch.config,prepare=prepare,inspect=inspect,ops=operations,scale=5)
    rows=verify(a.out)
    write(a.out/'heap.csv',rows)
    print('PASS list payload retention',len(rows))

