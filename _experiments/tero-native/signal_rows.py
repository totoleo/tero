"""Falsify a byte-length hint with unknown fields. Prototype bounded row lookahead."""
import argparse,json,os,shutil,subprocess,sys,tempfile
from pathlib import Path
from summary import need,read
from rightsize import sub
from run import COST
import holdout

lab=Path(__file__).resolve().parent
versions=[*holdout.refs,'peekRows']
seeds=[37547,39343,41117,43051]
families=['Groups','Ten','OneI32','Plus20']
shapes=[f+t for f in families for t in ['Even','Extra']]+['GroupsWide','TenWide','OneI32Varied','Plus20Wide']

def config():
    cfg=holdout.config()
    for f in families:
        cfg['profiles'][f+'Extra']=dict(cfg['profiles'][f+'Even'])
        COST[f+'Extra']=COST[f]
    return cfg

def prototype(repo):
    c=repo/'internal/jit/codec'
    r=c/'dec_reuse.go'
    f=c/'dec_reuse_leaf_rows.go'
    m=c/'dec_reuse_rows.go'
    src=sub(r.read_text(),'import (','import (\n "encoding/binary"')
    src=sub(src,'renewGroup        uint8','rowLimit uint16\n renewGroup uint8')
    call='harvestAndZeroRoot(plan, data, stash, len(buf))'
    src=sub(src,call,'stash.rowLimit = previewRows(plan,buf)\n'+call)
    src=sub(src,'if int(e.wireSize) > 2*inputSize {','if s.rowLimit==0 && int(e.wireSize) > 2*inputSize {')
    src=sub(src,'if visits >= maxStashSlices ||','if (stash.rowLimit!=0 && visits>=int(stash.rowLimit)) || visits >= maxStashSlices ||')
    r.write_text(src+'\n'+(lab/'cases/rowhint.go.txt').read_text())
    f.write_text(sub(f.read_text(),'for _, row := range m {','''visits:=0
    for _, row := range m {
        if s.rowLimit!=0 && visits>=int(s.rowLimit){break}
        visits++'''))
    m.write_text(sub(m.read_text(),'for _, ch := range children {','''visit:=children
    if r.next.next==nil && s.rowLimit!=0 && len(visit)>int(s.rowLimit) {visit=visit[:s.rowLimit]}
    for _, ch := range visit {'''))
    shutil.copyfile(lab/'extra/row_hint_test.go',c/'reuse_header_test.go')
    subprocess.run(['gofmt','-w',r,f,m],check=True)

def prepare(d):
    from snapshot import files,digest
    from harness import inputs
    originals=holdout.restore(d,lab/'row-guard.patch')
    shutil.copytree(d/'revised',d/'peekRows')
    prototype(d/'peekRows')
    proof={}
    pad=(lab/'cases/rowpad.go.txt').read_text()
    for name in versions:
        runner=d/name/'tests/synthetic_data_test.go'
        k='hash := sha256.New()'
        runner.write_text(sub(runner.read_text(),k,pad+'\n'+k))
        subprocess.run(['gofmt','-w',runner],check=True)
        tree=files(d/name)
        lib={k:v for k,v in tree.items() if not k.startswith(('docs/','tests/'))}
        proof[name]=dict(complete=digest(tree),library=digest(lib),harness=digest(inputs(tree)))
        if name in originals:need(proof[name]['library']==originals[name]['library'],name)
    need(len({r['harness'] for r in proof.values()})==1,'test harness')
    need(len({r['library'] for r in proof.values()})==4,'library variants')
    return proof

def check_pad(file):
    rows=file.read_text().splitlines()
    need('PASS' in rows and any(r.startswith('--- PASS: TestRowPadding ') for r in rows),file)
    seen={}
    for line in rows:
        if not line.startswith('PAD '):continue
        _,family,seed,n,a,b=line.split()
        key=family,int(seed)
        need(key not in seen and family in families and int(seed) in seeds and
             int(n)==(160 if family=='Plus20' else 800) and len(a)==64 and len(b)==64 and a!=b,line)
        seen[key]=(int(n),a,b)
    need(len(seen)==len(families)*len(seeds),file)
    return seen

def check_states(folder):
    import boundary,states
    for name,fn in [('continuous',states.result),('boundary',boundary.result)]:
        base=folder/name
        need(fn(base/'release8.log')==fn(base/'peekRows.log'),base)

def inspect(d,folder,plan):
    log=folder/'padding.log'
    if not log.is_file():
        cfg=d/'pad.json'
        cfg.write_text(json.dumps(plan['config']))
        env=dict(os.environ,TERO_MIX_CONFIG=str(cfg))
        where=d/'probe/tests'
        shutil.copytree(d/'peekRows',where.parent)
        shutil.copyfile(lab/'extra/row_padding_test.go',where/'row_padding_test.go')
        cmd=['go','test','-mod=readonly','-count=1','-v','-run','^TestRowPadding$',
             'archetypes_test.go','api_contract_test.go','synthetic_data_test.go','synthetic_mix_test.go','row_padding_test.go']
        with (d/'padding.log').open('x') as output:
            p=subprocess.run(cmd,cwd=where,env=env,stdout=output,stderr=subprocess.STDOUT)
        if p.returncode:print((d/'padding.log').read_text()[-1600:],flush=True)
        p.check_returncode()
        check_pad(d/'padding.log')
        shutil.copyfile(d/'padding.log',log)
    check_pad(log)
    if plan['smoke']:return
    for tag,command in [('continuous',['states.py','--checkptr']),('boundary',['boundary.py'])]:
        if not (folder/tag).exists():
            subprocess.run([sys.executable,'-B',lab/command[0],*command[1:],d/tag,d/'release8',d/'peekRows'],check=True)
            shutil.copytree(d/tag,folder/tag)
    check_states(folder)

def verify(folder):
    p,data=read(folder)
    need(p['versions'].split(',')==versions and p['config']==config(),folder)
    logs=(folder/'peekRows-unit.log').read_text().splitlines()
    need('PASS' in logs and any(x.startswith('--- PASS: TestReuseHeaderHint ') for x in logs),folder)
    if not p['smoke']:
        need(p['profiles'].split(',')==shapes and p['rounds']==6 and p['scale']==4 and
             p['seeds']==','.join(map(str,seeds)),folder)
        check_states(folder)
    pairs=0
    for (f,seed),(count,a,b) in check_pad(folder/'padding.log').items():
        if f+'Even' not in data or seed not in data[f+'Even']:continue
        x,y=[data[f+t][seed][0]['info'] for t in ['Even','Extra']]
        need(x['Digests']==[a] and y['Digests']==[b] and y['Input']-x['Input']==16391*count and
             y['Evolved']==count and x['Evolved']==0,(f,seed))
        for k in ('Count','Keys','Encoded','Edited'):need(x[k]==y[k],(f,seed,k))
        for k in ('ByType','ByService'):
            need(x[k].keys()==y[k].keys(),(f,seed,k))
            for name,(n,size) in x[k].items():
                delta=0
                if (k=='ByType' and name in ('ShortI32','GroupedMaps','TenLists')) or (
                    k=='ByService' and name in ('Nested','Groups','Ten','OneI32')):
                    delta=16391*(n//2)
                need(y[k][name]==[n,size+delta],(f,seed,k,name))
        pairs+=1
    need(pairs==(1 if p['smoke'] else 16),folder)
    return pairs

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
    print('PASS paired payloads and padding',verify(a.out))
