"""Hold input and code constant. Change destination selection only, paying for every placement decision."""
import argparse,json,os,shutil,subprocess,time
from hashlib import sha256
from pathlib import Path
from statistics import median
from summary import read,need,write
from rightsize import sub
import holdout,list_targets
from run import COST

lab=Path(__file__).resolve().parent
strategies=['oneList','bytesList','prefixList','countList']
paired=['oneList8','countList8','oneList','countList']
modes=dict(zip(strategies,['one','bytes','prefix','count']),oneList8='one',countList8='count')
recipes=['FeedPad','FeedFront','FeedLast','Feed','Fleet','FleetPad','Plan10','Plan10Pad','Long']
joined=['Feed','Fleet','Plan10','FeedLast','FleetPad','Plan10Pad','Plus20Wide','Plus20Drift']
seeds=[89443,91261,93281,95401]
hold=[224401,231431,248131,256177]

def config():
    c=holdout.config()
    for name in ('Feed','Long'):
        c['profiles'][name]=json.loads((lab/'bench/binding.json').read_text())['profiles'][name]
    COST['Plan10']=COST['Plus20']
    COST['Plus20Drift']=COST['Plus20']
    for shape in ['Feed','Fleet','Plan10']:
        for suffix in ['Pad','Front','Last']:
            c['profiles'][shape+suffix]=dict(c['profiles'][shape])
            if suffix=='Last':c['profiles'][shape+suffix]['evolve']=100
            COST[shape+suffix]=COST[shape]
    return c

def prepare(d,join=False):
    from snapshot import files,digest
    from harness import inputs
    refs=holdout.restore(d,lab/'row-guard.patch')
    proof={}
    for alias in paired if join else strategies:
        source='release8' if alias.endswith('8') else 'revised'
        target=d/alias
        shutil.copytree(d/source,target)
        list_targets.install(target,None)
        driver=target/'tests/synthetic_route_test.go'
        marker='hash := sha256.New()'
        path=target/'tests/synthetic_data_test.go'
        path.write_text(sub(path.read_text(),marker,(lab/'cases/list_padding.go.txt').read_text()+'\n'+marker))
        active=hold if join else seeds
        driver.write_text(sub((lab/'extra/route_test.go').read_text(),'ROUTE_SEEDS',','.join(map(str,active[:3]))))
        subprocess.run(['gofmt','-w',path,driver],check=True)
        tree=files(target)
        lib={k:v for k,v in tree.items() if not k.startswith(('tests/','docs/'))}
        proof[alias]=dict(complete=digest(tree),library=digest(lib),harness=digest(inputs(tree)))
        need(proof[alias]['library']==refs[source]['library'],alias)
    need(len({v['harness'] for v in proof.values()})==1,'harness')
    need(len({v['library'] for v in proof.values()})==(2 if join else 1),'library')
    return proof

def check_hashes(data,join):
    want=paired if join else strategies
    need(set(data)==set(want) and all(len(x)==64 for x in data.values()),'binary manifest')
    for key in want:need(data[key]==data['oneList8' if key.endswith('8') else 'oneList'],key)
    need(len(set(data.values()))==(2 if join else 1),'binaries')

def precheck(d,folder,plan):
    aliases=plan['versions'].split(',')
    fingerprints={k:sha256((d/'bin'/(k+'.test')).read_bytes()).hexdigest() for k in aliases}
    check_hashes(fingerprints,aliases==paired)
    out=folder/'binaries.json'
    if out.exists() and json.loads(out.read_text())!=fingerprints:out=folder/f'binaries-{time.time_ns()}.json'
    out.write_text(json.dumps(fingerprints,indent=2)+'\n')
    for name in aliases:
        log=folder/(name+'-routing.log')
        if log.is_file() and log.read_text().endswith('PASS\n'):continue
        print('Validate target identity, live heap, edits and all fields',name,flush=True)
        work=d/(name+'.log')
        cmd=['taskset','-c',plan['cpu'],d/'bin'/(name+'.test'),'-test.v',
             '-test.run','^Test(APIContract_Backend|SyntheticListHint|RouteMix)$','-test.timeout','25m']
        env=dict(os.environ,TERO_MIX_PROFILES=plan['profiles'],GOMAXPROCS='1',GOGC='100')
        with work.open('w') as f:result=subprocess.run(cmd,env=env,cwd=d/name/'tests',stdout=f,stderr=subprocess.STDOUT)
        if result.returncode:print(work.read_text()[-1600:])
        result.check_returncode()
        shutil.copyfile(work,log)

def calculate(folder):
    p,data=read(folder)
    aliases=p['versions'].split(',')
    join=aliases==paired
    order=(hold if join else seeds)
    need((join or aliases==strategies) and p['ops']==['Reuse','ReuseEdit'] and p['config']==config(),folder)
    if not p['smoke']:
        need(p['rounds']==6 and p['scale']==6 and p['seeds']==','.join(map(str,order))
             and p['profiles'].split(',')==(joined if join else recipes),folder)
    need((folder/'binaries.json').is_file(),folder)
    for path in folder.glob('binaries*.json'):check_hashes(json.loads(path.read_text()),join)
    rows=[]
    for v in aliases:
        lines=(folder/(v+'-routing.log')).read_text().splitlines()
        for k in ['TestAPIContract_Backend','TestSyntheticListHint','TestRouteMix']:
            need('PASS' in lines and any(x.startswith('--- PASS: '+k+' ') for x in lines),(folder,v,k))
        values={}
        for line in lines:
            if not line.startswith('ROUTE '):continue
            _,name,s,mode,*nums,digest=line.split()
            seed=int(s)
            need(name in data and seed in order[:3] and mode==modes[v],line)
            short,long,misplaced,swaps,decoders,objects,live=map(int,nums)
            if seed in data[name]:
                info=data[name][seed][0]['info']
                need(info['Digests']==[digest] and short==info['ByType'].get('ListOfPtrStructs_8',[0])[0]
                     and long==info['ByType']['ListOfPtrStructs_64'][0],line)
            need(decoders<=objects<=decoders+1 and live>0 and (name,seed) not in values,line)
            if mode=='count':need(misplaced==0,line)
            if mode=='one':need(misplaced==long and swaps==0 and objects==decoders,line)
            if name.endswith(('Pad','Front','Last')) and mode=='bytes':need(misplaced==short and swaps==0,line)
            if name in ('FeedFront','FeedLast') and mode=='prefix':need(misplaced==long and swaps==0,line)
            values[name,seed]=(short,long,misplaced,swaps,decoders,objects,live)
        need(len(values)==3*len(data),v)
        for profile in data:
            bykey=list(zip(*(values[profile,j] for j in order[:3])))
            rows.append(dict(profile=profile,version=v,short=sum(bykey[0]),long=sum(bykey[1]),
                             mismatches=sum(bykey[2]),switches=sum(bykey[3]),decoders=median(bykey[4]),
                             targets=median(bykey[5]),live_B=median(bykey[6]),min_B=min(bykey[6]),max_B=max(bykey[6])))
    for family in ['Feed','Fleet','Plan10']:
        for suffix in ['Pad','Front','Last']:
            key=family+suffix
            if key not in data:continue
            for s,(m,_,_) in data[key].items():
                info=m['info']
                for k in ('ListOfPtrStructs_8','ListOfPtrStructs_64'):
                    n,b=info['ByType'][k]
                    need(n>0 and b==n*16384,(key,k))
                if family in data:
                    other=data[family][s][0]['info']
                    need(info['Encoded']==other['Encoded'] and info['Edited']==other['Edited'],(key,s))
                if suffix=='Front':
                    twin=data[family+'Pad'][s][0]['info']
                    need(twin['Digests']!=info['Digests'] and twin['Input']==info['Input'] and
                         twin['ByType']==info['ByType'],(key,s))
    return rows

def verify(folder):
    rows=calculate(folder)
    import tempfile
    with tempfile.TemporaryDirectory() as d:
        tmp=Path(d)/'heap.csv'
        write(tmp,rows)
        need(tmp.read_bytes()==(folder/'heap.csv').read_bytes(),folder)
    return len(rows)

if __name__=='__main__':
    from guard_parts import bench
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('out',type=Path)
    p.add_argument('--cpu',type=int,default=min(os.sched_getaffinity(0)))
    p.add_argument('--smoke',action='store_true')
    p.add_argument('--resume',action='store_true')
    p.add_argument('--join',action='store_true')
    p.add_argument('--check-only',action='store_true')
    a=p.parse_args()
    if a.cpu not in os.sched_getaffinity(0):p.error('invalid CPU')
    links={'countList':'oneList'}
    if a.join:links.update(countList8='oneList8')
    else:links.update(bytesList='oneList',prefixList='oneList')
    if not a.check_only:
        bench(a.out.resolve(),a.cpu,a.smoke,a.resume,versions=paired if a.join else strategies,
              shapes=joined if a.join else recipes,seeds=hold if a.join else seeds,config=config,
              prepare=lambda d:prepare(d,a.join),inspect=lambda *args:None,smoke_count=2,
              shared=links,on_ready=precheck)
    write(a.out/'heap.csv',calculate(a.out))
    print('PASS',verify(a.out),'destination and timing records')
