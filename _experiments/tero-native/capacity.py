"""Direct comparison of the two current APIs and a bounded capacity predictor on identical input."""
from pathlib import Path
import argparse,json,os,shutil,subprocess
import holdout,seed_rates
from rightsize import sub
from run import COST
from summary import read,need,write

lab=Path(__file__).resolve().parent
versions=['sized8','append8','bands8']
seeds=[225143,231103,242377,259213,264991,271439,287117,291251,310081,327763,330509,348109]
profiles=['Plan10','Fleet','Plus20','Feed','Long','GroupsWide','TenWide','OneI32Wide','Small']
modes=('empty','fixed','hot')
ops=['Encode','ReuseEdit']
settings={'scale':3,'tail':2}

def config():
    c=holdout.config()
    b=json.loads((lab/'bench/binding.json').read_text())
    for k in ('Feed','Long','Small'):c['profiles'][k]=b['profiles'][k]
    COST['Plan10']=COST['Plus20']
    need(all(k in c['profiles'] for k in profiles),'profiles')
    return c

def apply(repo):
    base=repo/'internal/jit/codec'
    f=base/'enc_runtime.go'
    src=sub(f.read_text(),'"math"','"math"\n "math/bits"')
    src=sub(src,'encSizeHint atomic.Uint32','encSizeHint atomic.Uint32\n appendSizes *appendHints')
    src=sub(src,'return &encProg{\n\t\tentryPC:', 'return &encProg{\n appendSizes: newAppendHints(vt),\n entryPC:')
    src=sub(src,'hint := int(prog.encSizeHint.Load())','''hintSlot:=&prog.encSizeHint
    if base==0 && prog.appendSizes!=nil {
        hintSlot=prog.appendSizes.slot(dataPtr)
    }
    hint:=int(hintSlot.Load())
    // A large predicted shortage is a reason to measure, never to skip
    // validation. Keep the caller's storage when the message actually fits.
    if base==0 && avail>0 && avail<hint/2 {
        if exact,e:=runEncode(prog,nil,nil,wp);e==nil && exact>avail{
            dst=make([]byte,0,exact)
        }
    }''')
    need(src.count('prog.encSizeHint.Store')==3,'hint stores')
    src=src.replace('prog.encSizeHint.Store','hintSlot.Store')
    f.write_text(src+'\n'+(lab/'cases/append_width.go.txt').read_text())
    shutil.copyfile(lab/'extra/append_width_test.go',base/'append_width_test.go')
    subprocess.run(['gofmt','-w',f],check=True)

def prepare(root,mode):
    import buffers,append_lab
    from snapshot import files,digest
    from harness import inputs
    need(mode in modes,mode)
    original=holdout.restore(root,lab/'row-guard.patch')
    proof={}
    for name in versions:
        tmp=root/name
        shutil.copytree(root/'release8',tmp)
        use_append=name!='sized8'
        if name=='bands8':apply(tmp)
        if mode!='hot':buffers.patch(tmp,0 if mode=='empty' else 1024,use_append)
        elif use_append:append_lab.patch(tmp)
        tree=files(tmp)
        lib={k:v for k,v in tree.items() if not k.startswith(('docs/','tests/'))}
        proof[name]=dict(complete=digest(tree),library=digest(lib),harness=digest(inputs(tree)))
        need((name=='bands8')==(proof[name]['library']!=original['release8']['library']),name)
    need(proof['append8']['harness']==proof['bands8']['harness']!=proof['sized8']['harness'],'writer-only difference')
    return proof

def inspect(root,folder,plan):
    cmd=['go','test','-count=1','-gcflags=all=-d=checkptr=2','-mod=readonly','-v',
         '-run','^Test(Width|AdaptiveMapDirectWriter|MapList)','./internal/jit/codec']
    with (folder/'checkptr.log').open('w') as out:
        subprocess.run(cmd,cwd=root/'bands8',check=True,stdout=out,stderr=subprocess.STDOUT)

def validate(root,folder,plan):
    for name in versions:
        log=root/(name+'-check.log')
        test=log.read_text()
        need('--- PASS: TestAPIContract_AppendObjectApacheRead ' in test,name)
        shutil.copyfile(log,folder/(name+'-build.log'))

def calculate(folder,mode):
    p,data=read(folder)
    need(p['config']==config() and p['versions'].split(',')==versions and p['ops']==ops,folder)
    if not p['smoke']:
        need(p['profiles'].split(',')==profiles and p['rounds']==6 and
             list(map(int,p['seeds'].split(',')))==seeds and all(p[k]==v for k,v in settings.items()),folder)
    proof=json.loads((folder/'builds.json').read_text())['sources']
    need(proof['append8']['library']==proof['sized8']['library']!=proof['bands8']['library'],folder)
    need(proof['append8']['harness']==proof['bands8']['harness']!=proof['sized8']['harness'],folder)
    need(json.loads((folder/'mode.json').read_text())==dict(buffer=mode),folder)
    checked=(folder/'checkptr.log').read_text()
    for key in ('Hints','ConcurrentAppend','StaleHint'):
        need('--- PASS: TestWidth'+key+' ' in checked,key)
    for name in versions:
        log=(folder/(name+'-build.log')).read_text()
        need('--- PASS: TestAPIContract_AppendObjectApacheRead ' in log and 'FAIL' not in log,name)
        need(('--- PASS: TestSyntheticOutputBuffers ' in log)==(mode!='hot'),mode)
    if not p['smoke']:
        for k in profiles:
            batches=data[k].values()
            need(len({tuple(m['info']['Digests']) for m,_,_ in batches})==len(seeds),k)
    return seed_rates.calculate(p,data,not p['smoke'])

def match(folders):
    ref=None
    identity=None
    different=set()
    for name in modes:
        root=folders/('capacity-'+name)
        p,data=read(root)
        spec=json.loads((root/'builds.json').read_text())
        ident=[spec['compiler']]+[spec['sources'][key]['library'] for key in versions]
        different.add(spec['sources']['append8']['harness'])
        if ref is None:
            ref,identity=(p,data),ident
        else:
            need(ident==identity and p==ref[0],name)
            for k in profiles:
                for seed in seeds:need(ref[1][k][seed][0]==data[k][seed][0],(name,k,seed))
    need(len(different)==len(modes),'buffer variation')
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
        def checks(root,folder,plan):
            sig=folder/'mode.json'
            if sig.exists():need(json.loads(sig.read_text())==dict(buffer=a.mode),'buffer changed')
            sig.write_text(json.dumps(dict(buffer=a.mode))+'\n')
            inspect(root,folder,plan)
        bench(a.out.resolve(),a.cpu,a.smoke,a.resume,versions=versions,shapes=profiles,seeds=seeds,ops=ops,
              config=config,prepare=lambda root:prepare(root,a.mode),inspect=checks,on_ready=validate,**settings)
    for name,rows in calculate(a.out,a.mode).items():
        write(a.out/(name+'.csv'),rows)
        print('PASS',name,len(rows))
