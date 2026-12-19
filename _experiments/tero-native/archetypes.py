"""Run PR #8's actual BenchmarkArchetypes functions on six patch sets without editing the harness."""
from collections import Counter
from pathlib import Path
from statistics import median
from hashlib import sha256
import argparse,itertools,json,math,os,re,subprocess,tempfile,time
from summary import need,write
from empty_review import lab,base,proof

variants={
    'release8':[],
    'safeClean':['review-ready'],
    'guardClean':['review-ready','performance-guarded'],
    'countClean':['review-ready','performance-counted'],
    'emptyOnly':['empty-append'],
    'both':['review-ready','performance-guarded','empty-append'],
}
files={
    'archetypes_bench_test.go':'eb7b51a2da444b3d30df6e7d16665682ac9e05bfeeb2d8152cf6a8316d1ec963',
    'archetypes_test.go':'f344795116a81d7d164b9156df8336d413b3d202da2e1d87f216113a753a996d',
    'api_contract_test.go':'78f440f61dde92bfbb68a8ccbd9ae0e79938e3099c50659c8e7f62c595aa0b65'
}
profiles=('SmallRPCEnvelope StringHeavyOptional_Dense StringHeavyOptional_Sparse DeepStructTree '
          'ListOfPtrStructs_8 ListOfPtrStructs_64 PrimAndStringSlices_32 PrimAndStringSlices_256 '
          'ProdMapMatrix ScalarAndRequiredDense UltraWideSparse_136F NestedContainersAndSets '
          'EmptyStruct BinaryPayload_4KB UnionLike').split()
ops=['EncodeObject','AppendObject','DecodeObject','DecodeReuse']
compilers={'go126':'go version go1.26.12 linux/amd64','go127':'go version go1.27.5 linux/amd64'}
cases=list(itertools.product(ops,profiles))
comparisons=[('release8',k) for k in list(variants)[1:]]+[
    ('safeClean','guardClean'),('safeClean','countClean'),('guardClean','both')]
focus='^Test(APIContract_Backend|APIContract_AppendObjectApacheRead|Archetypes_EncodeDecodeParity)$'

def sequence(smoke):
    # Two Williams squares. In each square every variant is in each slot
    # once. Every directed neighbor pair occurs once per square.
    result=[]
    for row in [list(variants),[list(variants)[j] for j in (3,1,5,4,2,0)]]:
        block=[[row[(pos+i)%6] for pos in (0,1,5,2,4,3)] for i in (0,3,1,5,4,2)]
        for col in zip(*block):need(set(col)==set(row),'column')
        adj=Counter(pair for order in block for pair in zip(order,order[1:]))
        need(len(adj)==30 and set(adj.values())=={1},'order')
        result.extend(block)
    return result[:1] if smoke else result

def settings(smoke):
    return dict(orders=sequence(smoke),workers=1,gogc=100,benchtime='1x' if smoke else '150ms',
                run=focus,bench='^BenchmarkArchetypes_',smoke=smoke)

def sources(root,repo):
    from snapshot import files as capture,digest
    tar=subprocess.check_output(['git','archive',base],cwd=repo)
    records={}
    for key,patches in variants.items():
        wd=root/key
        wd.mkdir()
        subprocess.run(['tar','-xf','-','-C',wd],input=tar,check=True)
        for name in patches:
            subprocess.run(['git','apply','--whitespace=error',lab/(name+'.patch')],cwd=wd,check=True)
        snapshot=capture(wd)
        tested={key:sha256(snapshot['tests/'+key]).hexdigest() for key in files}
        code={k:v for k,v in snapshot.items() if not k.startswith(('tests/','docs/'))}
        records[key]=dict(full=digest(snapshot),library=digest(code),tested=tested,patches=patches)
    verify_sources(records)
    return records

def verify_sources(records):
    known=json.loads((lab/'raw/controls/cleanup/builds.json').read_text())['sources']
    optional=proof()['sources']
    expected={v:known[v]['library'] for v in list(variants)[:4]}
    expected.update(emptyOnly=optional['empty-append']['library'],both=optional['performance-guarded']['library'])
    need(set(records)==set(variants) and len(set(expected.values()))==len(variants),'build list')
    for key,rec in records.items():
        need(rec['tested']==files and rec['library']==expected[key] and rec['patches']==variants[key],key)

def validate(file):
    lines=file.read_text().splitlines()
    need('PASS' in lines and not any('FAIL' in l for l in lines),file)
    for key in ['APIContract_Backend','APIContract_AppendObjectApacheRead','Archetypes_EncodeDecodeParity']:
        need(any(l.startswith('--- PASS: Test'+key+' ') for l in lines),key)
    found={l.strip().split(' ')[2].split('/')[1] for l in lines if l.strip().startswith('--- PASS: TestArchetypes_EncodeDecodeParity/')}
    need(found==set(profiles),(file,found))

def parse(file):
    lines=file.read_text().splitlines()
    need('PASS' in lines and not any('FAIL' in l for l in lines),file)
    values={}
    for ln in lines:
        if not ln.startswith('BenchmarkArchetypes_') or 'ns/op' not in ln:continue
        label,n,*m=ln.split()
        name=re.sub('-1$','',label.removeprefix('BenchmarkArchetypes_'))
        key=tuple(name.split('/'))
        need(len(m)==8 and m[1::2]==['ns/op','MB/s','B/op','allocs/op'],ln)
        row=dict(iters=int(n),ns=float(m[0]),MBps=float(m[2]),B=int(m[4]),allocs=int(m[6]))
        need(key in cases and key not in values and row['iters']>0 and row['ns']>0 and row['MBps']>=0 and
             min(row['B'],row['allocs'])>=0 and all(math.isfinite(x) for x in row.values()),ln)
        values[key]=row
    need(list(values)==cases,(file,len(values)))
    return values

def run(repo,folder,core,smoke,resume):
    env={k:v for k,v in os.environ.items() if not k.startswith('TERO_') and k not in ('GOMEMLIMIT','GOFLAGS','GOROOT')}
    env.update(GOTOOLCHAIN='local',FRUGAL_NO_JIT='0',FRUGAL_CONTRACT_BACKEND='jit',GOGC='100',GOMAXPROCS='1')
    compiler=subprocess.check_output(['go','version'],env=env,text=True).strip()
    with tempfile.TemporaryDirectory() as td:
        root=Path(td)
        os.environ['D']=td
        record=sources(root,repo)
        config=settings(smoke)
        manifest=dict(settings=config,compiler=compiler,base=base,sources=record,cpu=core)
        file=folder/'settings.json'
        if resume:need(file.exists() and json.loads(file.read_text())==manifest,'resume settings')
        else:
            folder.mkdir(parents=True,exist_ok=False)
            file.write_text(json.dumps(manifest,indent=2)+'\n')
        def call(key,log,flags,verify):
            if log.is_file():
                verify(log)
                return
            temp=log.with_suffix('.part')
            start=time.time_ns()
            with temp.open('w') as f:
                result=subprocess.run(['taskset','-c',str(core),root/(key+'.test'),*flags],
                       cwd=root/key/'tests',env=env,stdout=f,stderr=subprocess.STDOUT)
            if result.returncode:raise RuntimeError((key,temp.read_text()[-1500:]))
            verify(temp)
            if verify==parse:
                info=dict(name=key,start_ns=start,end_ns=time.time_ns(),sha256=sha256(temp.read_bytes()).hexdigest())
                log.with_suffix('.json').write_text(json.dumps(info)+'\n')
            temp.rename(log)
        for key in variants:
            print(compiler,key,flush=True)
            subprocess.run(['go','test','-mod=readonly','-c','-o',root/(key+'.test'),*files],
                           cwd=root/key/'tests',env=env,check=True)
            call(key,folder/(key+'-parity.log'),['-test.v','-test.run',focus,'-test.count=1'],validate)
        for i,order in enumerate(config['orders']):
            print('round',i+1,' '.join(order),flush=True)
            target=folder/('run%02d'%(i+1))
            target.mkdir(exist_ok=True)
            for key in order:
                call(key,target/(key+'.log'),['-test.run','^$','-test.bench',config['bench'],
                     '-test.benchtime',config['benchtime'],'-test.count=1','-test.benchmem'],parse)

def calculate(folder,smoke=False):
    p=json.loads((folder/'settings.json').read_text())
    verify_sources(p['sources'])
    need(p['base']==base and p['settings']==settings(smoke),folder)
    for key in variants:validate(folder/(key+'-parity.log'))
    rows=[]
    pairs=[]
    results=[]
    end=0
    for index,order in enumerate(p['settings']['orders']):
        target=folder/('run%02d'%(index+1))
        data={}
        for slot,key in enumerate(order):
            file=target/(key+'.log')
            info=json.loads(file.with_suffix('.json').read_text())
            need(info['name']==key and info['sha256']==sha256(file.read_bytes()).hexdigest() and
                 end<=info['start_ns']<info['end_ns'],file)
            end=info['end_ns']
            data[key]=parse(file)
            for (op,prof),metrics in data[key].items():
                need((metrics['iters']==1)==smoke,(file,prof,op))
                rows.append(dict(run=index+1,slot=slot+1,version=key,op=op,profile=prof,**metrics))
        results.append(data)
    columns=('ns','B','allocs')
    for base_key,version in comparisons:
        for op in ops:
            for label in profiles+['EqualCount']:
                members=profiles if label=='EqualCount' else [label]
                def get(run,writer,col):
                    return sum(run[writer][op,name][col] for name in members)/len(members)
                ratios=[get(run,base_key,'ns')/get(run,version,'ns') for run in results]
                observations={prefix+'_'+metric:median(get(r,key,metric) for r in results)
                             for key,prefix in [(base_key,'base'),(version,'candidate')] for metric in columns}
                lo,hi=(sorted(ratios)[2],sorted(ratios)[-3]) if len(ratios)==12 else (None,None)
                pairs.append(dict(base=base_key,candidate=version,op=op,profile=label,rounds=len(ratios),
                           gain=median(ratios),low3=lo,high3=hi,wins=sum(r>1 for r in ratios),**observations))
    return {'measurements':rows,'summary':pairs}

def verify(root,repo=None):
    saved=None
    if repo is not None:
        with tempfile.TemporaryDirectory() as td:
            os.environ['D']=td
            saved=sources(Path(td),repo)
    for sub,go in compilers.items():
        p=json.loads((root/sub/'settings.json').read_text())
        if saved is None:saved=p['sources']
        need(saved==p['sources'] and p['compiler']==go,sub)
        for sheet,rows in calculate(root/sub).items():
            with tempfile.TemporaryDirectory() as td:
                path=Path(td)/(sheet+'.csv')
                write(path,rows)
                need(path.read_bytes()==(root/sub/path.name).read_bytes(),path)
    return f'{len(variants)} builds x {len(profiles)} archetypes x {len(ops)} operations x 12 rounds x 2 compilers'

if __name__=='__main__':
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('repo',type=Path)
    parser.add_argument('out',type=Path)
    parser.add_argument('--cpu',type=int,default=min(os.sched_getaffinity(0)))
    parser.add_argument('--smoke',action='store_true')
    parser.add_argument('--resume',action='store_true')
    parser.add_argument('--check-only',action='store_true')
    parser.add_argument('--verify-both',action='store_true')
    args=parser.parse_args()
    if args.verify_both:
        print('PASS',verify(args.out,args.repo.resolve()))
    else:
        if not args.check_only:
            need(args.cpu in os.sched_getaffinity(0),'CPU')
            run(args.repo.resolve(),args.out,args.cpu,args.smoke,args.resume)
        for name,rows in calculate(args.out,args.smoke).items():
            write(args.out/(name+'.csv'),rows)
            print('PASS',name,len(rows))
