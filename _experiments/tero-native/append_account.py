"""Count actual failed writes, requested byte capacities and spare bytes without timing them."""
from pathlib import Path
from collections import defaultdict
import argparse,json,os,shutil,subprocess,tempfile
from summary import need,read,write
from rightsize import sub
from cold_append import lab,capacity,versions,profiles,seeds,ops,prepare,verify_sources

def instrument(folder):
    f=folder/'internal/jit/codec/enc_runtime.go'
    src=f.read_text()
    i=src.index('func AppendObject(')
    top,body=src[:i],src[i:]
    site='out := dst[base:cap(dst)]'
    body=sub(body,site,site+'\n traceInitial=len(out)\n traceCalls++')
    site='if errors.Is(err, errNoMem) {'
    body=sub(body,site,site+'\n traceRetries++')
    f.write_text(top+body+'''
// For a single-threaded diagnostic executable only.
var traceInitial,traceRetries,traceCalls int
func AppendStats()(int,int,int){return traceInitial,traceRetries,traceCalls}
func ResetAppendStats(){traceInitial,traceRetries,traceCalls=0,0,0}
''')
    shutil.copyfile(lab/'extra/append_account_test.go',folder/'tests/append_account_test.go')

def calculate(folder,official=None,study=None):
    if study is None:
        import cold_append as study
        verify=lambda spec:study.verify_sources(spec,'empty')
        versions=study.versions
        ops=study.ops
    else:
        verify=study.verify_sources
        versions=study.versions if 'adaptive' in study.versions else study.versions[:2]
        ops=['Encode']
    profiles,seeds=study.profiles,study.seeds
    logged=json.loads((folder/'sources.json').read_text())
    verify(logged)
    if official:
        need(logged==json.loads((official/'builds.json').read_text())['sources'],'same code')
        _,data=read(official)
    ref=None
    rows=[]
    expected=capacity.config()['batch']
    for name in versions:
        log=(folder/(name+'.log')).read_text().splitlines()
        for target in ('AppendAccount','APIContract_Backend'):
            need('PASS' in log and any(x.startswith('--- PASS: Test'+target+' ') for x in log),name)
        sample={}
        aggregate=defaultdict(lambda:[0]*5)
        covered=defaultdict(set)
        for ln in log:
            if not ln.startswith('APPEND '):continue
            _,prof,seed,op,kind,count,total,retries,discarded,spare,digest=ln.split()
            seed=int(seed)
            c,t,r,d,s=map(int,(count,total,retries,discarded,spare))
            key=prof,seed,op,kind
            need(prof in profiles and op in ops and seed in seeds and key not in sample,ln)
            need(t>=c>0 and 0<=r<=c and r<=d<=t and (r==0)==(d==0) and s>=0,ln)
            sample[key]=c,t,digest
            covered[prof,seed,op].add(digest)
            for k in (kind,'Overall'):
                dest=aggregate[prof,op,k]
                for j,val in enumerate((c,t,r,d,s)):dest[j]+=val
        if ref is None:ref=sample
        else:need(ref==sample,'different writes')
        for prof in profiles:
            for seed in seeds:
                for op in ops:
                    key=(prof,seed,op)
                    need(len(covered[key])==1,key)
                    facts=[v for k,v in sample.items() if k[:3]==key]
                    need(sum(x[0] for x in facts)==expected,key)
                    if official:
                        info=data[prof][seed][0]['info']
                        length=info['Encoded' if op=='Encode' else 'Edited']
                        need(covered[key]==set(info['Digests']) and sum(x[1] for x in facts)==length,key)
                        need({k[3]:v[0] for k,v in sample.items() if k[:3]==key}=={k:v[0] for k,v in info['ByType'].items()},key)
        for (prof,op,kind),(c,t,r,d,s) in sorted(aggregate.items()):
            rows.append(dict(profile=prof,op=op,kind=kind,version=name,count=c,encoded=t,
                retries=r,miss_rate=r/c,failed_capacity=d,spare=s,unused_per_msg=(d+s)/c,
                requested_per_msg=(d+s+t)/c))
    return rows

def measure(folder):
    need(not folder.exists(),'use a new folder')
    with tempfile.TemporaryDirectory() as t:
        root=Path(t)
        os.environ['D']=t
        trees=prepare(root,'empty')
        tmp=root/'output'
        tmp.mkdir()
        (tmp/'sources.json').write_text(json.dumps(trees,indent=2)+'\n')
        cfg=root/'shapes.json'
        cfg.write_text(json.dumps(capacity.config()))
        for name in versions:
            dest=root/name
            instrument(dest)
            env=dict(os.environ,GOMAXPROCS='1',GOTOOLCHAIN='local',FRUGAL_NO_JIT='0',
                     FRUGAL_CONTRACT_BACKEND='jit',TERO_MIX_CONFIG=str(cfg),TERO_MIX_PROFILES=','.join(profiles))
            cmd=['go','test','-mod=readonly','-count=1','-v','-timeout=15m','-run','^Test(APIContract_Backend|AppendAccount)$',
                 'archetypes_test.go','api_contract_test.go','synthetic_data_test.go','synthetic_mix_test.go','append_account_test.go']
            log=tmp/(name+'.log')
            print('counting',name,flush=True)
            with log.open('x') as f:
                rc=subprocess.run(cmd,cwd=dest/'tests',env=env,stdout=f,stderr=subprocess.STDOUT)
            if rc.returncode:print(log.read_text()[-1800:],flush=True)
            rc.check_returncode()
        write(tmp/'summary.csv',calculate(tmp))
        shutil.copytree(tmp,folder)

if __name__=='__main__':
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('out',type=Path)
    p.add_argument('--check-only',action='store_true')
    p.add_argument('--official',type=Path)
    a=p.parse_args()
    if not a.check_only:measure(a.out)
    print('PASS',len(calculate(a.out,a.official)),'counters')
