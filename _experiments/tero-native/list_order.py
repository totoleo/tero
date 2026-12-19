"""Keep every message, change only the order in which the two lists occupy their fixed slots."""
import argparse,hashlib,json,os,shutil,subprocess,tempfile,time
from statistics import median
from pathlib import Path
from summary import need,read,write
import holdout,item_batch,list_targets,seed_rates
from rightsize import sub
from run import COST

lab=Path(__file__).resolve().parent
versions=['oneList','countList']
seeds=[642371,657763,675121,693371,714157,732997,759547,785597]
families=['Feed','Plan10']
suffixes=['','Cycle1','Cycle8','Cycle64']
profiles=[k+s for k in families for s in suffixes]

def config():
    cfg=item_batch.config()
    for name in families:
        for s in suffixes[1:]:
            cfg['profiles'][name+s]=dict(cfg['profiles'][name])
            COST[name+s]=COST[name]
    return cfg

def prepare(d):
    from snapshot import files,digest
    from harness import inputs
    refs=holdout.restore(d,lab/'row-guard.patch')
    a=d/versions[0]
    shutil.copytree(d/'revised',a)
    list_targets.install(a,None)
    test=a/'tests/synthetic_list_order_test.go'
    test.write_text(sub((lab/'extra/list_order_test.go').read_text(),'ORDER_SEEDS',','.join(map(str,seeds))))
    src=a/'tests/synthetic_data_test.go'
    marker='hash := sha256.New()'
    src.write_text(sub(src.read_text(),marker,'if err:=simListOrder(name,trace.frames);err!=nil{return nil,err}\n'+marker))
    subprocess.run(['gofmt','-w',test,src],check=True)
    shutil.copytree(a,d/versions[1])
    tree=files(a)
    lib={k:v for k,v in tree.items() if not k.startswith(('tests/','docs/'))}
    proof=dict(complete=digest(tree),library=digest(lib),harness=digest(inputs(tree)))
    need(refs['revised']['library']==proof['library'] and files(d/versions[1])==tree,'isolated policy')
    return {k:proof for k in versions}

def precheck(d,out,plan):
    hashes={v:hashlib.sha256((d/'bin'/(v+'.test')).read_bytes()).hexdigest() for v in versions}
    need(len(set(hashes.values()))==1,'same binary')
    path=out/'binaries.json'
    if path.exists():path=out/('binaries-'+str(time.time_ns())+'.json')
    path.write_text(json.dumps(hashes,indent=2)+'\n')
    cmd=['taskset','-c',plan['cpu'],d/'bin/countList.test','-test.v','-test.run','^Test(APIContract_Backend|SyntheticListHint|ListOrder)$']
    with (out/'order.log').open('w') as f:
        subprocess.run(cmd,cwd=d/'countList/tests',stdout=f,stderr=subprocess.STDOUT,check=True,
            env=dict(os.environ,TERO_MIX_PROFILES=plan['profiles'],GOMAXPROCS='1'))

def calculate(folder):
    p,data=read(folder)
    for name in folder.glob('binaries*.json'):
        h=json.loads(name.read_text())
        need(set(h)==set(versions) and len(set(h.values()))==1 and len(h[versions[0]])==64,name)
    need((folder/'binaries.json').exists() and p['config']==config() and p['ops']==['Reuse','ReuseEdit']
         and p['versions'].split(',')==versions,folder)
    if not p['smoke']:
        need(p['profiles'].split(',')==profiles and list(map(int,p['seeds'].split(',')))==seeds
             and p['rounds']==6 and p['scale']==5,folder)
    lines=(folder/'order.log').read_text().splitlines()
    for test in ['APIContract_Backend','SyntheticListHint','ListOrder']:
        need('PASS' in lines and any(l.startswith('--- PASS: Test'+test+' ') for l in lines),test)
    controls={}
    for line in lines:
        if not line.startswith('ORDER '):continue
        _,name,s,ns,nl,switches,ordered,short,long,nonlist=line.split()
        seed,a,b,n=int(s),int(ns),int(nl),int(switches)
        need(seed in seeds and name in data and (name,seed) not in controls and a>=b>0 and n%2==0,line)
        if 'Cycle' in name:
            width=int(name.split('Cycle')[1])
            need(n==2*((b+width-1)//width),(name,n,b))
        controls[name,seed]=(a,b,n,ordered,short,long,nonlist)
        if seed in data[name]:
            meta,timed,_=data[name][seed]
            info=meta['info']
            need(info['Digests']==[ordered] and info['ByType']['ListOfPtrStructs_8'][0]==a
                 and info['ByType']['ListOfPtrStructs_64'][0]==b,(name,s))
            for op in p['ops']:
                need(sum(timed['oneList',op,j]['slot']==0 for j in range(p['rounds']))==p['rounds']//2,(name,op))
    rows=[]
    for key in families:
        if key not in data:continue
        for seed in seeds:
            block=[controls[key+s,seed] for s in suffixes]
            need(len({v[3] for v in block})==len(suffixes),'distinct order')
            need(len({v[:2]+v[4:] for v in block})==1,(key,seed,'sequences or non-list indexes changed'))
            if seed not in data[key]:continue
            def body(suffix):
                r=dict(data[key+suffix][seed][0]['info'])
                del r['Digests']
                return r
            need(all(body(s)==body('') for s in suffixes),(key,seed,'unequal cohort'))
            for s,(a,b,n,digest,*_) in zip(suffixes,block):
                rows.append(dict(profile=key+s,seed=seed,short=a,long=b,transitions=n,fraction=n/(a+b),digest=digest))
    results=seed_rates.calculate(p,data)
    for row in results['seed-summary']:
        target=row['profile']
        keep=[r for r in rows if r['profile']==target]
        row['switches']=median(r['transitions'] for r in keep)
        row['fraction']=median(r['fraction'] for r in keep)
    results['order']=rows
    return results

def verify(folder):
    reports=calculate(folder)
    with tempfile.TemporaryDirectory() as d:
        for name,rows in reports.items():
            file=Path(d)/(name+'.csv')
            write(file,rows)
            need(file.read_bytes()==(folder/file.name).read_bytes(),name)
    return len(reports['order'])

if __name__=='__main__':
    from guard_parts import bench
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('out',type=Path)
    p.add_argument('--cpu',type=int,default=min(os.sched_getaffinity(0)))
    p.add_argument('--smoke',action='store_true')
    p.add_argument('--check-only',action='store_true')
    p.add_argument('--resume',action='store_true')
    a=p.parse_args()
    if a.cpu not in os.sched_getaffinity(0):p.error('invalid CPU')
    if not a.check_only:
        bench(a.out.resolve(),a.cpu,a.smoke,a.resume,versions=versions,shapes=profiles,seeds=seeds,
              config=config,prepare=prepare,inspect=lambda *args:None,smoke_count=4,scale=5,
              shared={'countList':'oneList'},on_ready=precheck)
        for name,rows in calculate(a.out).items():write(a.out/(name+'.csv'),rows)
    print('PASS list order',verify(a.out))

