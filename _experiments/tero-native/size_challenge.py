"""Test both directions of size error. Equal-sized frames with varying rows, and stable rows with varying data."""
import argparse,json,os,shutil,subprocess
from pathlib import Path
import holdout,rightsize,row_demand
from rightsize import sub
from run import COST
from summary import read,need

lab=Path(__file__).resolve().parent
versions=['release8','revised','scaledRows','countRows']
families=['Groups','Ten','OneI32']
seeds=[57037,59557,61843,63929]
shapes=[f+t for f in families for t in ('Wide','Block64','Even','Text','Thin') if not(f=='OneI32' and t=='Thin')]

def config():
    c=holdout.config()
    c['batch']=320
    for f in families:
        for suffix in ('Block64','Even','Thin','Text'):
            if f+suffix not in shapes:continue
            source=f+('Wide' if suffix=='Block64' else 'Even')
            prof=dict(c['profiles'][source])
            if suffix!='Block64':prof['burst']=320
            c['profiles'][f+suffix]=prof
            COST[f+suffix]=COST[f]
    return c

def prepare(d):
    from snapshot import files,digest
    from harness import inputs
    original=holdout.restore(d,lab/'row-guard.patch')
    for name in versions[2:]:shutil.copytree(d/'accepted',d/name)
    rightsize.patch(d/'scaledRows','proportional')
    row_demand.prototype(d/'countRows')
    proof={}
    for name in versions:
        runner=d/name/'tests/synthetic_data_test.go'
        src=sub(runner.read_text(),'w, err := freflect.Append(nil, obj)','sizeChallenge(obj,name,i-start)\n w, err := freflect.Append(nil, obj)')
        src=sub(src,'hash := sha256.New()','if strings.HasSuffix(name,"Block64"){padToBlock(trace)}\n hash := sha256.New()')
        runner.write_text(src+'\n'+(lab/'cases/size_challenge.go.txt').read_text())
        subprocess.run(['gofmt','-w',runner],check=True)
        tree=files(d/name)
        lib={k:v for k,v in tree.items() if not k.startswith(('tests/','docs/'))}
        proof[name]=dict(complete=digest(tree),library=digest(lib),harness=digest(inputs(tree)))
        if name in original:need(proof[name]['library']==original[name]['library'],name)
    need(len({r['harness'] for r in proof.values()})==1,'test harness')
    need(len({r['library'] for r in proof.values()})==4,'library variants')
    return proof

def parse(file):
    lines=file.read_text().splitlines()
    need('PASS' in lines and any(s.startswith('--- PASS: TestSizeContrast ') for s in lines),file)
    seen={}
    for row in lines:
        if not row.startswith('VOLUME '):continue
        _,name,sd,count,a,b=row.split()
        key=name,int(sd)
        need(name in shapes and name.endswith(('Block64','Thin','Text')) and key not in seen and key[1] in seeds
             and int(count)==(160 if name.endswith('Text') else 320) and len(a)==len(b)==64 and a!=b,row)
        seen[key]=a,b
    need(len(seen)==32,file)
    return seen

def inspect(d,folder,plan):
    log=folder/'volume.log'
    if log.exists():parse(log);return
    cfg=d/'trial.json'
    cfg.write_text(json.dumps(plan['config']))
    shutil.copytree(d/'revised',d/'probe')
    tests=d/'probe/tests'
    shutil.copyfile(lab/'extra/size_challenge_test.go',tests/'size_challenge_test.go')
    cmd=['go','test','-mod=readonly','-v','-count=1','-run','^TestSizeContrast$',
         'archetypes_test.go','api_contract_test.go','synthetic_data_test.go','synthetic_mix_test.go','size_challenge_test.go']
    with (d/'trial.log').open('x') as output:
        ret=subprocess.run(cmd,cwd=tests,env=dict(os.environ,TERO_MIX_CONFIG=str(cfg)),stdout=output,stderr=subprocess.STDOUT)
    if ret.returncode:print((d/'trial.log').read_text()[-1200:],flush=True)
    ret.check_returncode()
    parse(d/'trial.log')
    shutil.copyfile(d/'trial.log',log)
    print('PASS 32 byte and count contrasts',flush=True)

def verify(folder):
    p,data=read(folder)
    need(p['versions'].split(',')==versions and p['config']==config(),folder)
    if not p['smoke']:
        need(p['profiles'].split(',')==shapes and p['rounds']==6 and p['scale']==4 and
             p['seeds']==','.join(map(str,seeds)),folder)
    row_demand.check_unit(folder/'countRows-unit.log')
    for name in versions:need('PASS' in (folder/(name+'-unit.log')).read_text().splitlines(),name)
    seen=0
    for (name,seed),(a,b) in parse(folder/'volume.log').items():
        if name not in data or seed not in data[name]:continue
        base=next(f for f in families if name.startswith(f))+('Wide' if name.endswith('Block64') else 'Even')
        x,y=[data[q][seed][0]['info'] for q in (base,name)]
        need(x['Digests']==[a] and y['Digests']==[b] and x['Keys']==y['Keys'] and x['Count']==y['Count']==320,name)
        if name.endswith('Block64'):
            need(y['Evolved']==320 and y['Input']==320*65536 and x['Encoded']==y['Encoded'] and x['Edited']==y['Edited'],name)
            for t in ('InputP50','InputP95','InputP99'):need(y[t]==65536,name)
        else:
            delta=160*128*(192-12) if name.endswith('Text') else -320*128*(8+3+12)
            need(y['Input']==y['Encoded']==x['Input']+delta and y['Evolved']==0,name)
        seen+=1
    need(seen==(1 if p['smoke'] else 32),folder)
    return seen

if __name__=='__main__':
    from guard_parts import bench
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('out',type=Path)
    p.add_argument('--cpu',type=int,default=min(os.sched_getaffinity(0)))
    p.add_argument('--smoke',action='store_true')
    p.add_argument('--resume',action='store_true')
    a=p.parse_args()
    if a.cpu not in os.sched_getaffinity(0):p.error('invalid CPU')
    bench(a.out.resolve(),a.cpu,a.smoke,a.resume,versions=versions,shapes=shapes,seeds=seeds,
          config=config,prepare=prepare,inspect=inspect,smoke_count=2,scale=4)
    print('PASS',verify(a.out),'matched checks')

