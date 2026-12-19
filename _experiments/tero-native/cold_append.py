"""Test zero-capacity append hints, including the paths where the hints must stay unused."""
from pathlib import Path
import argparse,json,os,shutil,subprocess
from summary import read,need,write
import capacity,wrapper_width,seed_rates,empty_review

lab=Path(__file__).resolve().parent
versions=['append8','deep8','emptyOnly']
profiles=['Plan10','Fleet','Feed','GroupsWide','TenWide','OneI32Wide','Small','TenEven','Long']
seeds=[1409003,1415017,1437107,1460309,1479917,1510007,1532039,1553441,1575071,1611061,1630303,1660619]
ops=capacity.ops
modes=capacity.modes
settings=dict(scale=4,tail=2)

def prepare(root,mode):
    from snapshot import files,digest
    from harness import inputs
    saved=wrapper_width.prepare(root,mode)
    del saved['bands8']
    dest=root/'emptyOnly'
    shutil.copytree(root/'append8',dest)
    subprocess.run(['git','apply','--whitespace=error',empty_review.patch],cwd=dest,check=True)
    tree=files(dest)
    lib={k:v for k,v in tree.items() if not k.startswith(('docs/','tests/'))}
    saved['emptyOnly']=dict(complete=digest(tree),library=digest(lib),harness=digest(inputs(tree)))
    verify_sources(saved,mode)
    return saved

def verify_sources(saved,mode):
    need(set(saved)==set(versions),'version list')
    need(len({v['library'] for v in saved.values()})==3 and len({v['harness'] for v in saved.values()})==1,'sources')
    need(saved['emptyOnly']['library']==empty_review.proof()['sources']['empty-append']['library'],'isolated commit')
    prior=json.loads((lab/'raw/controls'/('deep-'+mode)/'builds.json').read_text())['sources']
    for k in versions[:2]:need(saved[k]==prior[k],k)

def inspect(root,folder,plan,mode):
    sig=folder/'mode.json'
    if sig.exists():need(json.loads(sig.read_text())==dict(buffer=mode),'buffer changed')
    sig.write_text(json.dumps(dict(buffer=mode))+'\n')
    cmd=['go','test','-count=1','-gcflags=all=-d=checkptr=2','-mod=readonly','-v',
         '-run','^Test(EmptyHint|AdaptiveMapDirectWriter|MapList)','./internal/jit/codec']
    log=folder/'checkptr.log'
    with log.open('w') as out:
        result=subprocess.run(cmd,cwd=root/'emptyOnly',stdout=out,stderr=subprocess.STDOUT)
    if result.returncode:raise RuntimeError(log.read_text()[-2048:])
    empty_review.summary(log,empty_review.focused)

def validate(root,folder,plan):
    for name in versions:
        log=root/(name+'-check.log')
        need('--- PASS: TestAPIContract_AppendObjectApacheRead ' in log.read_text(),name)
        shutil.copyfile(log,folder/(name+'-build.log'))

def calculate(folder,mode):
    p,data=read(folder)
    need(p['config']==capacity.config() and p['versions'].split(',')==versions and p['ops']==ops,folder)
    if not p['smoke']:
        need(p['profiles'].split(',')==profiles and p['rounds']==6 and list(map(int,p['seeds'].split(',')))==seeds
             and all(p[k]==v for k,v in settings.items()),folder)
    verify_sources(json.loads((folder/'builds.json').read_text())['sources'],mode)
    need(json.loads((folder/'mode.json').read_text())==dict(buffer=mode),folder)
    empty_review.summary(folder/'checkptr.log',empty_review.focused)
    for name in versions:
        log=(folder/(name+'-build.log')).read_text()
        need('--- PASS: TestAPIContract_AppendObjectApacheRead ' in log and 'FAIL' not in log,name)
        need(('--- PASS: TestSyntheticOutputBuffers ' in log)==(mode!='hot'),mode)
    if not p['smoke']:
        for k in profiles:
            need(len({tuple(m['info']['Digests']) for m,_,_ in data[k].values()})==len(seeds),k)
    return seed_rates.calculate(p,data,not p['smoke'])

def match(folders):
    ref=None
    harnesses=set()
    for mode in modes:
        root=folders/('cold-'+mode)
        p,data=read(root)
        spec=json.loads((root/'builds.json').read_text())
        ident=[spec['compiler']]+[spec['sources'][key]['library'] for key in versions]
        harnesses.add(spec['sources']['append8']['harness'])
        samples={k:[data[k][seed][0] for seed in seeds] for k in profiles}
        if ref is None:ref=(p,samples,ident)
        else:need(ref==(p,samples,ident),mode)
    need(len(harnesses)==len(modes),'buffer variation')
    return len(profiles)*len(seeds)

if __name__=='__main__':
    from guard_parts import bench
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('out',type=Path)
    p.add_argument('--mode',choices=modes,required=True)
    p.add_argument('--cpu',type=int,default=min(os.sched_getaffinity(0)))
    p.add_argument('--smoke',action='store_true')
    p.add_argument('--resume',action='store_true')
    p.add_argument('--check-only',action='store_true')
    a=p.parse_args()
    if a.cpu not in os.sched_getaffinity(0):p.error('invalid CPU')
    if not a.check_only:
        bench(a.out.resolve(),a.cpu,a.smoke,a.resume,versions=versions,shapes=profiles,seeds=seeds,ops=ops,
              config=capacity.config,prepare=lambda root:prepare(root,a.mode),on_ready=validate,
              inspect=lambda root,folder,plan:inspect(root,folder,plan,a.mode),**settings)
    for name,rows in calculate(a.out,a.mode).items():
        write(a.out/(name+'.csv'),rows)
        print('PASS',name,len(rows))
