"""Compare immediate hint updates to an eight-observation window. Control for changes in message size."""
import argparse,json,os,shutil,subprocess
from pathlib import Path
from summary import read,need,write
from rightsize import sub
from run import COST
import capacity,cold_append,decay_check,seed_rates

lab=Path(__file__).resolve().parent
versions=['append8','emptyOnly','adaptive']
modes=('empty','hot')
seeds=[1921919,1954303,1976431,1999061,2020081,2042081,2061329,2088409]
steps=[1,4,8,32,800]
levels={'AfterSpike':-1,**{'Plateau'+str(n):n for n in steps}}
profiles=[*levels,'Plan10','Feed','Long','Small','GroupsWide','TenWide']
ops=capacity.ops
settings={'scale':3,'tail':0}

def config():
    c=capacity.config()
    for k,n in levels.items():
        c['profiles'][k]=dict(c['profiles']['TenEven'],level=n)
        COST[k]=COST['Ten']
    return c

def install(repo):
    f=repo/'tests/synthetic_data_test.go'
    s=sub(f.read_text(),'type simProfile struct {','type simProfile struct {\n Level int @json:"level"@'.replace('@',chr(96)))
    s=sub(s,'type simTrace struct {','type simTrace struct {\n members string')
    key='w, err := freflect.Append(nil, obj)'
    s=sub(s,key,'''if (p.Level>0 && (i-start)%2==0) || (p.Level==-1&&i==start){
       v:=obj.(*simDeep)
       for _,ms:=range v.Rows[0][0][0][0][0][0][0][0]{
          for _,m:=range ms{
             for k,value:=range m{m[k]=value+"abcdefghijklmnop"}
          }
       }
    }
    '''+key)
    key='hash := sha256.New()'
    f.write_text(sub(s,key,(lab/'cases/plateau.go.txt').read_text()+key))
    info=repo/'tests/simlab_linux_test.go'
    s=sub(info.read_text(),'type labInfo struct {','type labInfo struct {\n Members []string')
    key='m.Digests = append(m.Digests, t.digest)'
    info.write_text(sub(s,key,key+'\n m.Members=append(m.Members,t.members)'))
    subprocess.run(['gofmt','-w',f,info],check=True)

def verify_sources(proof):
    ref=decay_check.proof()['sources']['append-adaptive']['library']
    need(proof['adaptive']['library']==ref,'age update')
    prior=json.loads((lab/'raw/controls/append-account/sources.json').read_text())
    for k in versions[:2]:need(proof[k]['library']==prior[k]['library'],k)
    need(len({v['harness'] for v in proof.values()})==1 and set(proof)==set(versions),'versions')

def prepare(root,mode):
    from snapshot import files,digest
    from harness import inputs
    cold_append.prepare(root,mode)
    shutil.copytree(root/'emptyOnly',root/'adaptive')
    subprocess.run(['git','apply','--whitespace=error',lab/'append-decay.patch'],cwd=root/'adaptive',check=True)
    proof={}
    for name in versions:
        dest=root/name
        install(dest)
        tree=files(dest)
        code={k:v for k,v in tree.items() if not k.startswith(('docs/','tests/'))}
        proof[name]=dict(complete=digest(tree),library=digest(code),harness=digest(inputs(tree)))
    verify_sources(proof)
    return proof

def inspect(root,folder,plan,mode):
    sig=folder/'mode.json'
    if sig.exists():need(json.loads(sig.read_text())==dict(buffer=mode),'buffer changed')
    sig.write_text(json.dumps(dict(buffer=mode))+'\n')
    cmd=['go','test','-count=1','-gcflags=all=-d=checkptr=2','-mod=readonly','-v','-run',
         '^Test(EmptyHint|AdaptiveMapDirectWriter|MapList)','./internal/jit/codec']
    log=folder/'checkptr.log'
    with log.open('w') as out:
        result=subprocess.run(cmd,cwd=root/'adaptive',stdout=out,stderr=subprocess.STDOUT)
    if result.returncode:raise RuntimeError(log.read_text()[-2048:])

def validate(root,folder,plan):
    for name in versions:
        src=root/(name+'-check.log')
        need('--- PASS: TestAPIContract_AppendObjectApacheRead ' in src.read_text(),name)
        shutil.copyfile(src,folder/(name+'-build.log'))

def calculate(folder,mode):
    p,data=read(folder)
    need(p['config']==config() and p['versions'].split(',')==versions and p['ops']==ops,folder)
    if not p['smoke']:
        need(p['profiles'].split(',')==profiles and p['rounds']==6 and list(map(int,p['seeds'].split(',')))==seeds and
             all(p[k]==v for k,v in settings.items()),folder)
    verify_sources(json.loads((folder/'builds.json').read_text())['sources'])
    need(json.loads((folder/'mode.json').read_text())==dict(buffer=mode),folder)
    decay_check.summary(folder/'checkptr.log',decay_check.empty_review.focused+('EmptyHintDecay',))
    for name in versions:
        text=(folder/(name+'-build.log')).read_text()
        need('--- PASS: TestAPIContract_AppendObjectApacheRead ' in text and 'FAIL' not in text,name)
        need(('--- PASS: TestSyntheticOutputBuffers ' in text)==(mode=='empty'),mode)
    ordered=[]
    for seed in list(data['AfterSpike']):
        docs=set()
        hashes=set()
        for name,n in levels.items():
            info=data[name][seed][0]['info']
            x=1 if n<0 else 800
            need(info['Count']==1600 and info['Encoded']==info['Input']==x*5585+(1600-x)*3537 and
                 info['ByType']=={'TenLists':[1600,info['Encoded']]},info)
            key=info['Members'][0]
            need(len(key)==64,'missing order evidence')
            if n>0:
                docs.add((key,info['Edited']))
                hashes.add(info['Digests'][0])
            ordered.append(dict(profile=name,seed=seed,level=n,large=x,small=1600-x,
                  total=info['Input'],edited=info['Edited'],members=key,ordered=info['Digests'][0]))
        need(len(docs)==1 and len(hashes)==len(steps),'message contents or order')
    return dict(seed_rates.calculate(p,data,not p['smoke']),ordering=ordered)

def match(folder):
    reference=None
    harnesses=set()
    for mode in modes:
        root=folder/('decay-'+mode)
        p,d=read(root)
        build=json.loads((root/'builds.json').read_text())
        keys=[build['compiler']]+[build['sources'][k]['library'] for k in versions]
        harnesses.add(build['sources']['adaptive']['harness'])
        inputs={x:[d[x][s][0] for s in seeds] for x in profiles}
        if reference is None:reference=(p,inputs,keys)
        else:need(reference==(p,inputs,keys),'input mismatch')
    need(len(harnesses)==len(modes),'runner')
    return len(profiles)*len(seeds)

if __name__=='__main__':
    from guard_parts import bench
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('out',type=Path)
    parser.add_argument('--mode',choices=modes,required=True)
    parser.add_argument('--cpu',type=int,default=min(os.sched_getaffinity(0)))
    parser.add_argument('--smoke',action='store_true')
    parser.add_argument('--resume',action='store_true')
    parser.add_argument('--check-only',action='store_true')
    a=parser.parse_args()
    need(a.cpu in os.sched_getaffinity(0),'CPU')
    if not a.check_only:
        bench(a.out.resolve(),a.cpu,a.smoke,a.resume,versions=versions,shapes=profiles,seeds=seeds,ops=ops,smoke_count=len(levels),
              config=config,prepare=lambda root:prepare(root,a.mode),on_ready=validate,
              inspect=lambda root,folder,plan:inspect(root,folder,plan,a.mode),**settings)
    for name,rows in calculate(a.out,a.mode).items():
        write(a.out/(name+'.csv'),rows)
        print('PASS',name,len(rows))
