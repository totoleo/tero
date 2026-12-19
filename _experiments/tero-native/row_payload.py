"""Test a shared, checked list body instead of copying whole map encoders."""
from pathlib import Path
import argparse,os,json,re,shutil,subprocess
import flat_write,holdout
from rightsize import sub
from summary import read,need
from run import COST

lab=Path(__file__).resolve().parent
versions=['release8','flatCalls','sharedRows','directRowsWrite']
profiles=['OneI32Varied','OneI32Even','OneI32','OneI32Wide','Matrix','Plan10','Plus20Drift','Fleet','GroupsWide']
seeds=[807319,834733,857683,873509]
operations=['Encode','ReuseEdit']
loc='internal/jit/codec/enc_runtime.go'

def config():
    cfg=flat_write.config()
    base=json.loads((lab/'bench/binding.json').read_text())
    cfg['profiles']['Matrix']=base['profiles']['Matrix']
    return cfg

def change(src,direct=False):
    helper=(lab/'cases/row_payload.go.txt').read_text()
    if direct:
        setup='base,off,pc:=p.flatBase,p.flatTerms[0].lenOff,p.leafPC'
        body='''size:=*(*int)(unsafe.Add(el,off))
            if len(buf)-pos<base || uint(size)>uint(len(buf)-pos-base){return pos,row[i:]}
            args:=struct{out,src unsafe.Pointer;size int}{unsafe.Pointer(&buf[pos]),el,size}
            vm.Enter(pc,unsafe.Pointer(&args))
            pos+=base+size'''
    else:
        setup='base:=p.flatBase'
        body='''if len(buf)-pos<base{return pos,row[i:]}
            n:=p.writePayload(buf[pos:],el)
            if n==0{return pos,row[i:]}
            pos+=n'''
    helper=sub(sub(helper,'SETUP',setup),'WRITE',body)
    marker='// measureMapStruct receives'
    src=sub(src,marker,helper+'\n'+marker)
    for name,variable,prog in [('I32ListRef','row','child'),('I64ListPtr','list','vProg'),('StrListPtr','list','vProg')]:
        for measure in (True,False):
            fn='func '+('measure' if measure else 'encode')+'MapWithPair('
            start=src.index('case mapFast'+name+':',src.index(fn))
            end=src.index('\n\tcase ',start)
            block=src[start:end]
            if variable=='row':
                block=sub(block,'var child *encProg','child := md.vEncProg.Load()')
            loop='for _, '+('el' if variable=='row' else 'ep')+' := range '+variable+' {'
            if measure:
                target='size' if variable=='row' else 'sz'
                addition=f'if {prog}.isPayloadRow() {{ {target}+={prog}.measurePayloadRow({variable}); continue }}'
            else:
                addition=f'if w==nil && {prog}.isPayloadRow() {{ n,rest:={prog}.writePayloadRow(buf[pos:],{variable}); pos+=n; {variable}=rest }}'
            block=sub(block,loop,addition+'\n'+loop)
            src=src[:start]+block+src[end:]
    return src

def prepare(d):
    from snapshot import files,digest
    from harness import inputs
    previous=holdout.restore(d,lab/'row-guard.patch')
    proof={'release8':previous['release8']}
    original=(d/'release8'/loc).read_text()
    for name in versions[1:]:
        root=d/name
        shutil.copytree(d/'release8',root)
        target=root/loc
        target.write_text(flat_write.transform(original,name) if name=='flatCalls' else change(original,name=='directRowsWrite'))
        subprocess.run(['gofmt','-w',target],check=True)
        tree=files(root)
        lib={k:v for k,v in tree.items() if not k.startswith(('docs/','tests/'))}
        control=dict(lib)
        control[loc]=original.encode()
        need(digest(control)==proof['release8']['library'],name)
        proof[name]=dict(complete=digest(tree),library=digest(lib),harness=digest(inputs(tree)))
    need(len({p['library'] for p in proof.values()})==4 and len({p['harness'] for p in proof.values()})==1,proof)
    old=json.loads((lab/'raw/controls/flat/builds.json').read_text())['sources']
    for k in versions[:2]:need(proof[k]==old[k],k)
    return proof

def edge_evidence(folder):
    source=[]
    for name in versions:
        lines=(folder/(name+'-edges.log')).read_text().splitlines()
        for test in ('FlatRowWires','FlatMapMutation','MapListCursor','MapListPayload','MapListPayloadConcurrency','AdaptiveMapDirectWriter'):
            need(any(l.startswith('--- PASS: Test'+test+' ') for l in lines),test)
        need('PASS' in lines and not any('FAIL' in l for l in lines),name)
        sample=[x for x in lines if x.startswith(('FLAT ','PAYLOAD '))]
        need(len(sample)==2 and any(x.startswith('FLAT 129 ') for x in sample),name)
        source.append(sample)
    need(len(set(map(tuple,source)))==1,source)
    return source[0]

def inspection(d,folder,plan):
    for name in versions:
        codec=d/name/'internal/jit/codec'
        tests=['flat_rows_test.go','map_list_payload_test.go']
        for f in tests:shutil.copyfile(lab/'extra'/f,codec/f)
        out=folder/(name+'-edges.log')
        with out.open('w') as f:
            proc=subprocess.run(['go','test','-mod=readonly','-gcflags=all=-d=checkptr=2','-count=1','-v',
                 '-run','^Test(FlatRowWires|FlatMapMutation|AdaptiveMapDirectWriter|MapList)','./internal/jit/codec'],
                 cwd=d/name,stdout=f,stderr=subprocess.STDOUT)
        if proc.returncode:print(out.read_text()[-1200:])
        proc.check_returncode()
        for f in tests:(codec/f).unlink()
    print('PASS',edge_evidence(folder),flush=True)

def verify(folder):
    p,data=read(folder)
    need(p['versions'].split(',')==versions and p['ops']==operations and p['config']==config(),folder)
    if not p['smoke']:
        need(p['profiles'].split(',')==profiles and list(map(int,p['seeds'].split(',')))==seeds
             and p['rounds']==6 and p['scale']==4,folder)
    return edge_evidence(folder)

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
              config=config,prepare=prepare,inspect=inspection,ops=operations,scale=4)
    print('PASS payload rows',verify(a.out))

