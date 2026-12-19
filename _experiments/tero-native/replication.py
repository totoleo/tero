"""Independent input seeds. Keep the six order permutations together for inference."""
import argparse,json,os,shutil,subprocess
from pathlib import Path
from summary import read,need,write
import holdout,row_demand
from rightsize import sub
from run import OPS

lab=Path(__file__).resolve().parent
versions=['release8','revised','countRows']
# Set before measuring these batches and keep the same traffic on both Go releases.
seeds=[102847,112061,121723,137239,147481,158353,162901,174061,181873,197077,203657,214373]
profiles=['Plan10','Fleet','Plus20','Plus20Wide','Plus20Drift','Plus20Even','Plus20Front','GroupsWide','TenWide','OneI32Even']
settings={'scale':10,'tail':4}

def prepare(d):
    from snapshot import files,digest
    from harness import inputs
    original=holdout.restore(d,lab/'row-guard.patch')
    shutil.copytree(d/'accepted',d/'countRows')
    row_demand.prototype(d/'countRows')
    insertion=(lab/'cases/row_order.go.txt').read_text()
    proof={}
    for name in versions:
        runner=d/name/'tests/synthetic_data_test.go'
        marker='hash := sha256.New()'
        runner.write_text(sub(runner.read_text(),marker,insertion+'\n'+marker))
        subprocess.run(['gofmt','-w',runner],check=True)
        tree=files(d/name)
        lib={k:v for k,v in tree.items() if not k.startswith(('tests/','docs/'))}
        proof[name]=dict(complete=digest(tree),library=digest(lib),harness=digest(inputs(tree)))
        if name in original:need(proof[name]['library']==original[name]['library'],name)
    need(len({v['harness'] for v in proof.values()})==1,'test harness')
    need(len({v['library'] for v in proof.values()})==3,'independent implementations')
    return proof

def calculate(folder):
    p,data=read(folder)
    need(p['config']==row_demand.config() and p['versions'].split(',')==versions and p['ops']==list(OPS),folder)
    if not p['smoke']:
        need(p['profiles'].split(',')==profiles and p['rounds']==6 and
             list(map(int,p['seeds'].split(',')))==seeds and all(p[k]==v for k,v in settings.items()),folder)
    proof=json.loads((folder/'builds.json').read_text())
    ref=json.loads((lab/'raw/controls/demand/builds.json').read_text())['sources']
    for key in ('revised','countRows'):
        need(ref[key]==proof['sources'][key],key)
    need(proof['compiler'] in ('go version go1.26.12 linux/amd64','go version go1.27.5 linux/amd64'),folder)
    row_demand.check_unit(folder/'countRows-unit.log')
    for key in versions:
        unit=(folder/(key+'-unit.log')).read_text().splitlines()
        need('PASS' in unit and any(x.startswith('--- PASS: TestMapListCursor ') for x in unit),key)
    if not p['smoke']:
        for seed in seeds:
            x,y=[data['Plus20'+suffix][seed][0]['info'] for suffix in ('Even','Front')]
            need(x['Input']+2624800==y['Input'] and x['Encoded']==y['Encoded'] and x['Edited']==y['Edited'],seed)
            need(x['Evolved']==0 and y['Evolved']==320,seed)
        for key,batches in data.items():
            need(len(set(tuple(m['info']['Digests']) for m,_,_ in batches.values()))==len(seeds),key)
    from seed_rates import calculate as aggregate
    return aggregate(p,data,balanced=not p['smoke'])

def same_inputs(root):
    x,y=[root/s for s in ('go126','go127')]
    a,b=[json.loads((f/'builds.json').read_text()) for f in (x,y)]
    need(a['sources']==b['sources'] and a['compiler']=='go version go1.26.12 linux/amd64' and
         b['compiler']=='go version go1.27.5 linux/amd64','toolchain check')
    (p,left),(q,right)=map(read,(x,y))
    need(p==q and not p['smoke'],'identical run specifications')
    n=0
    for key in profiles:
        for seed in seeds:
            need(left[key][seed][0]==right[key][seed][0],(key,seed))
            n+=1
    return n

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
            config=row_demand.config,prepare=prepare,inspect=lambda *args:None,ops=list(OPS),**settings)
    for name,results in calculate(a.out).items():
        write(a.out/(name+'.csv'),results)
        print('PASS',name,len(results))

