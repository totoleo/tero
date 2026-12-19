"""Hold the append API fixed and isolate looking through singleton list layers."""
import argparse,json,os,shutil,subprocess
from pathlib import Path
import capacity,seed_rates
from rightsize import sub
from summary import read,need,write

lab=Path(__file__).resolve().parent
versions=['append8','bands8','deep8']
seeds=[1021003,1045231,1063661,1084037,1102067,1121041,1148267,1168279]
profiles=['TenWide','TenEven','Ten','GroupsWide','Plan10']
ops=capacity.ops
modes=capacity.modes
settings={'scale':2,'tail':0}

def extend(repo):
    c=repo/'internal/jit/codec'
    f=c/'enc_runtime.go'
    src=sub(f.read_text(),'type appendHints struct {','type appendHints struct {\n wrappers uint8')
    src=sub(src,'return &appendHints{offset: uintptr(f.F)}','''h:=&appendHints{offset:uintptr(f.F)}
        // Only slices with a known list or set element may be followed.
        // A binary field is itself a slice but its elements are bytes.
        for t:=f.Type;t.V!=nil && h.wrappers<12;t=t.V{
            if t.V.T!=defs.T_list && t.V.T!=defs.T_set || t.V.S.Kind()!=reflect.Slice{break}
            h.wrappers++
        }
        return h''')
    src=sub(src,'n = (*sliceHeader)(src).len','''row:=(*sliceHeader)(src)
        // A path of singletons has just one possible next header.
        // Never traverse a sibling or save references into an input.
        for left:=h.wrappers;left>0 && row.len==1;left--{
            row=(*sliceHeader)(row.data)
        }
        n=row.len''')
    f.write_text(src)
    shutil.copyfile(lab/'extra/deep_width_test.go',c/'deep_width_test.go')
    subprocess.run(['gofmt','-w',f],check=True)

def prepare(root,mode):
    from snapshot import files,digest
    from harness import inputs
    proof=capacity.prepare(root,mode)
    del proof['sized8']
    shutil.copytree(root/'bands8',root/'deep8')
    extend(root/'deep8')
    tree=files(root/'deep8')
    lib={k:v for k,v in tree.items() if not k.startswith(('docs/','tests/'))}
    proof['deep8']=dict(complete=digest(tree),library=digest(lib),harness=digest(inputs(tree)))
    need(len({p['library'] for p in proof.values()})==3 and len({p['harness'] for p in proof.values()})==1,'sources')
    return proof

def inspect(root,folder,plan,mode):
    sig=folder/'mode.json'
    if sig.exists():need(json.loads(sig.read_text())==dict(buffer=mode),'buffer changed')
    sig.write_text(json.dumps(dict(buffer=mode))+'\n')
    cmd=['go','test','-count=1','-gcflags=all=-d=checkptr=2','-mod=readonly','-v',
         '-run','^Test(Width|AdaptiveMapDirectWriter|MapList)','./internal/jit/codec']
    log=folder/'checkptr.log'
    with log.open('w') as out:
        p=subprocess.run(cmd,cwd=root/'deep8',check=False,stdout=out,stderr=subprocess.STDOUT)
    if p.returncode:print(log.read_text()[-2048:],flush=True)
    p.check_returncode()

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
    proof=json.loads((folder/'builds.json').read_text())['sources']
    control=json.loads((lab/'raw/controls'/('capacity-'+mode)/'builds.json').read_text())['sources']
    for v in versions[:2]:need(control[v]==proof[v],v)
    need(proof['append8']['harness']==proof['deep8']['harness'] and
         proof['deep8']['library'] not in [proof[v]['library'] for v in versions[:2]],folder)
    need(json.loads((folder/'mode.json').read_text())==dict(buffer=mode),folder)
    check=(folder/'checkptr.log').read_text()
    for key in ('Hints','ConcurrentAppend','StaleHint','Wrappers'):
        need('--- PASS: TestWidth'+key+' ' in check and 'FAIL' not in check,key)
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
        root=folders/('deep-'+mode)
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
