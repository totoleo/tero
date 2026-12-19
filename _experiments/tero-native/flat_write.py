"""Move the length decision or the whole leaf writer outside the nested loop. No generated user code."""
from pathlib import Path
import argparse,json,os,re,shutil,subprocess
import holdout
from summary import need,read,write
from rightsize import sub
from run import COST

lab=Path(__file__).resolve().parent
versions=['release8','flatSize','flatCalls','flatLoop']
profiles=['OneI32Varied','OneI32','OneI32Even','OneI32Wide','Plan10','Plus20Drift','Plus20','Fleet','GroupsWide']
seeds=[405021,421369,444993,456911]
operations=['Encode','ReuseEdit']

def material(name):return (lab/'cases'/('flat_'+name+'.go.txt')).read_text()

def transform(original,mode):
    need(mode in versions[1:],mode)
    src=original
    # The cached pointer can only be present after successful compilation.
    # Iteration order, nil checks and resolution on the cold path stay intact.
    anchor='case mapFastI32ListRef:\n\t\tm := *(*map[int32][]unsafe.Pointer)(mapPtr)'
    src=sub(src,anchor+'\n\t\tsize := 6 + 9*len(m)',anchor+'''
        size:=6+9*len(m)
        if child:=md.vEncProg.Load();md.vMapDesc==nil && simpleRowLength(child){
            return measureFlatRows(m,size,child),nil
        }''')
    for tag in ('I64','Str'):
        start=src.index('case mapFast'+tag+'ListPtr:',src.index('func measureMapWithPair('))
        end=src.index('for ',src.index('vProg, err := md.resolveEncProg(false)',start))
        src=src[:end]+'''if simpleRowLength(vProg){return measureFlatRows(m,sz'''+('+9*len(m)' if tag=='Str' else '')+''',vProg),nil}
        '''+src[end:]
    src+='\n'+material('measure')
    if mode=='flatSize':return src
    if mode=='flatLoop':
        src=sub(src,'type encProg struct {','type encProg struct {\nrowLeaf *rowLeafWriter')
        src=sub(src,'return &encProg{\n\t\tentryPC:','return &encProg{\nrowLeaf:buildRowLeaf(vt,ir),\nentryPC:')
        src+='\n'+material('write')
        check='child.rowLeaf!=nil'
        setup='layout:=*p.rowLeaf'
        body='''
            value:=*(*string)(unsafe.Add(el,layout.text))
            length:=len(value)
            if length<=len(buf)-pos-30{
                first:=buf[pos:pos+18]
                binary.BigEndian.PutUint32(first,layout.h1)
                binary.BigEndian.PutUint64(first[3:],*(*uint64)(unsafe.Add(el,layout.first)))
                binary.BigEndian.PutUint32(first[11:],layout.h2)
                binary.BigEndian.PutUint32(first[14:],uint32(length))
                pos+=18
                pos+=copy(buf[pos:],value)
                last:=buf[pos:pos+12]
                binary.BigEndian.PutUint32(last,layout.h3)
                binary.BigEndian.PutUint64(last[3:],*(*uint64)(unsafe.Add(el,layout.last)))
                last[11]=0
                pos+=12
                continue
            }'''
    else:
        check='child.leafPC!=0 && len(child.flatTerms)==1'
        setup='base,offset,pc:=p.flatBase,p.flatTerms[0].lenOff,p.leafPC'
        body='''
            size:=*(*int)(unsafe.Add(el,offset))
            if size<=len(buf)-pos-base{
                args:=struct{out,src unsafe.Pointer;size int}{unsafe.Pointer(&buf[pos]),el,size}
                vm.Enter(pc,unsafe.Pointer(&args))
                pos+=base+size
                continue
            }'''
    marker=anchor+'\n\t\tbinary.BigEndian.PutUint32(buf[2:], uint32(len(m)))'
    src=sub(src,marker,marker+'''
        if child:=md.vEncProg.Load();w==nil && md.vMapDesc==nil && child!=nil && '''+check+''' {
            return writeFlatRows(child,buf,m)
        }''')
    return src+'\n'+sub(sub(material('rows'),'SETUP',setup),'DIRECT',body)

def config():
    c=holdout.config()
    COST['Plan10']=COST['Plus20']
    COST['Plus20Drift']=COST['Plus20']
    return c

def prepare(d):
    from snapshot import files,digest
    from harness import inputs
    baseline=holdout.restore(d,lab/'row-guard.patch')
    loc='internal/jit/codec/enc_runtime.go'
    original=(d/'release8'/loc).read_text()
    trees={'release8':baseline['release8']}
    for name in versions[1:]:
        root=d/name
        shutil.copytree(d/'release8',root)
        target=root/loc
        target.write_text(transform(original,name))
        subprocess.run(['gofmt','-w',target],check=True)
        tree=files(root)
        lib={k:v for k,v in tree.items() if not k.startswith(('docs/','tests/'))}
        control=dict(lib)
        control[loc]=original.encode()
        need(digest(control)==baseline['release8']['library'],'unexpected code')
        trees[name]=dict(library=digest(lib),complete=digest(tree),harness=digest(inputs(tree)))
    need(len({t['library'] for t in trees.values()})==len(versions),'variants')
    need(len({t['harness'] for t in trees.values()})==1,'inputs')
    return trees

def unit(folder):
    specs=[]
    for v in versions:
        log=(folder/(v+'-edge.log')).read_text()
        for test in ('FlatRowWires','FlatMapMutation','AdaptiveMapDirectWriter'):
            need('--- PASS: Test'+test+' ' in log,(folder,v,test))
        rows=[s for s in log.splitlines() if s.startswith('FLAT ')]
        need(len(rows)==1 and 'FAIL' not in log and re.fullmatch(r'FLAT 129 \d+ \d+ [a-f0-9]{64}',rows[0]),v)
        specs.append(rows[0])
    need(len(set(specs))==1,specs)
    return specs[0]

def active(d,folder,plan):
    # Instrument a separate copy so no timed call writes a counter.
    tmp=d/'probe'
    shutil.copytree(d/'flatLoop',tmp)
    f=tmp/'internal/jit/codec/enc_runtime.go'
    s=f.read_text()
    for name,metric in [('measureFlatRows','FlatSizes'),('writeFlatRows','FlatWrites')]:
        line=s.index('\n',s.index('func '+name))
        s=s[:line]+f'\n {metric}++'+s[line:]+'\nvar '+metric+' int\n'
    f.write_text(s)
    tests=tmp/'tests'
    shutil.copyfile(lab/'extra/flat_hits_test.go',tests/'flat_hits_test.go')
    cfg=d/'active.json'
    cfg.write_text(json.dumps(config()))
    with (folder/'coverage.log').open('w') as log:
        cmd=['go','test','-mod=readonly','-count=1','-v','-run','^TestFlatHits$',
            'archetypes_test.go','api_contract_test.go','synthetic_data_test.go','synthetic_mix_test.go','flat_hits_test.go']
        subprocess.run(cmd,cwd=tests,stdout=log,stderr=subprocess.STDOUT,check=True,env=dict(os.environ,TERO_MIX_CONFIG=str(cfg)))

def inspect(d,folder,plan):
    for name in versions:
        test=d/name/'internal/jit/codec/flat_rows_test.go'
        shutil.copyfile(lab/'extra/flat_rows_test.go',test)
        cmd=['go','test','-count=1','-mod=readonly','-gcflags=all=-d=checkptr=2','-v','-run',
              '^Test(FlatRowWires|FlatMapMutation|AdaptiveMapDirectWriter|MapList)','./internal/jit/codec']
        with (folder/(name+'-edge.log')).open('w') as output:
            result=subprocess.run(cmd,cwd=d/name,stdout=output,stderr=subprocess.STDOUT)
        test.unlink()
        result.check_returncode()
    print('PASS equal outputs, direct writer and partial writes',unit(folder),flush=True)
    active(d,folder,plan)

def verify(folder):
    p,data=read(folder)
    need(p['config']==config() and p['versions'].split(',')==versions and p['ops']==operations,folder)
    if not p['smoke']:
        need(p['profiles'].split(',')==profiles and p['rounds']==6 and p['scale']==4 and list(map(int,p['seeds'].split(',')))==seeds,folder)
    hits=(folder/'coverage.log').read_text()
    seen=set()
    need('--- PASS: TestFlatHits ' in hits,'path counts')
    for line in hits.splitlines():
        if not line.startswith('HITS '):continue
        _,k,n,target,measured,written,digest=line.split()
        seen.add(k)
        need(int(n)==1600 and int(measured)>=int(target) and written==target,(k,target,measured,written))
        if k in data:
            ref=data[k][seeds[0]][0]['info']
            need(ref['Digests']==[digest] and ref['ByType'].get('ShortI32',[0])[0]==int(target),k)
    need(seen==set(profiles),seen)
    return unit(folder)

if __name__=='__main__':
    from guard_parts import bench
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('out',type=Path)
    p.add_argument('--smoke',action='store_true')
    p.add_argument('--cpu',type=int,default=min(os.sched_getaffinity(0)))
    p.add_argument('--resume',action='store_true')
    p.add_argument('--check-only',action='store_true')
    a=p.parse_args()
    if a.cpu not in os.sched_getaffinity(0):p.error('invalid CPU')
    if not a.check_only:
        bench(a.out.resolve(),a.cpu,a.smoke,a.resume,versions=versions,shapes=profiles,seeds=seeds,
              config=config,ops=operations,prepare=prepare,inspect=inspect,scale=4)
    print('PASS',verify(a.out))
