"""Build unrolled list-element readers for a sequence of field kinds. No fixture values or field IDs in the loops."""
import argparse,json,os,shutil,subprocess
from pathlib import Path
from summary import read,need
import holdout,item_batch
from rightsize import sub
lab=Path(__file__).resolve().parent
versions=['revised','itemSpan','linearSpan','linearPack']
seeds=[76001,78787,80923,83311]
shapes=['Long','SpreadLong','Short','Feed','Fleet','Plan10','Plus20Drift','GroupsWide']
ops=['Decode','Reuse','ReuseEdit']
# Capture one frequent structural family. The generated function tests actual
# headers and uses the offsets, initializer behavior and presence policy of the
# resolved type. Other families continue through the standard decoder.
signature=('i64','*string','*i32','double','list','map','enum')

def generate(signature,tight):
    out=[]
    emit=out.append
    recognizers=[]
    starts=[]
    offsets=[]
    widths={'i64':8,'double':8,'i32':4,'enum':4}
    for i,kind in enumerate(signature):
        bare=kind.lstrip('*')
        indirect=kind.startswith('*')
        need(not indirect or bare in ('i32','string'),kind)
        recognizers.append(f'ops[{i}].kind!=defs.T_{bare} || ops[{i}].indirect!={str(indirect).lower()}')
        offsets.append(f'unsafe.Add(dst,plan[{i}].off)')
        if bare not in widths:starts.append((i,bare))
    checks='if len(fields)!='+str(len(signature))+'||'+'||'.join(recognizers)+'{return nil}\n'
    emit('func (plan itemPlan) try(src []byte,dst unsafe.Pointer,slab *noscanSlab,stash *reuseStash,lists *stringListBlock)int{')
    emit(f'if len(plan)!={len(signature)}{{return 0}}')
    emit('if len(src)>itemMaxBytes{src=src[:itemMaxBytes]};pos:=0')
    emit('total:=0')
    for i,kind in enumerate(signature):
        t=kind.lstrip('*')
        emit(f'at{i}:=0')
        if t not in widths:
            cap={'map':16,'list':8,'string':1}[t]
            emit(f'var text{i} [{cap}]itemText; n{i}:=0')
        emit(f'if len(src)-pos>=4 && binary.BigEndian.Uint32(src[pos:])>>8==plan[{i}].header'+'{')
        emit(f'pos+=3;at{i}=pos')
        if t in widths:
            emit(f'pos+={widths[t]};if pos>=len(src){{return 0}}')
        else:
            if t=='string':emit(f'n{i}=1')
            elif t=='list':
                emit('if len(src)-pos<5 || src[pos]!=byte(defs.T_string){return 0}')
                emit(f'n{i}=int(binary.BigEndian.Uint32(src[pos+1:]));pos+=5')
            else:
                need(t=='map',t)
                emit('if len(src)-pos<6 || src[pos]!=byte(defs.T_string) || src[pos+1]!=byte(defs.T_string){return 0}')
                emit(f'n{i}=int(binary.BigEndian.Uint32(src[pos+2:]))*2;pos+=6')
            emit(f'if n{i}<1||n{i}>len(text{i}){{return 0}}')
            emit(f'for j:=0;j<n{i};j++'+'{')
            emit('if len(src)-pos<4{return 0}; size:=int(binary.BigEndian.Uint32(src[pos:]));pos+=4')
            emit('if size>=len(src)-pos{return 0}')
            emit(f'text{i}[j]=itemText{{uint16(pos),uint16(pos+size)}};pos+=size;total+=size')
            emit('}')
        emit(f'}}else if !plan[{i}].optional{{return 0}}')
    emit('if pos>=len(src)||src[pos]!=0{return 0}')
    if tight:
        emit('var owner string; if total>0{slab.ensure(total,1); b:=slab.buf[slab.pos:slab.pos+total]; slab.pos+=total; cursor:=0')
        for i,_ in starts:
            emit(f'for j,r:=range text{i}[:n{i}]'+'{')
            emit('size:=copy(b[cursor:],src[r.lo:r.hi]);')
            emit(f'text{i}[j]=itemText{{uint16(cursor),uint16(cursor+size)}};cursor+=size'+'}')
        emit('owner=unsafe.String(unsafe.SliceData(b),total)}')
    else:
        emit('owner:=slab.allocString(src[:pos])')
        # total is used in the compact variant only.
        out=[line.replace('total:=0','').replace(';total+=size','') for line in out]
        emit=out.append
    emit('get:=func(r itemText) string{if r.lo==r.hi{return ""}; return owner[r.lo:r.hi]}')
    for i,kind in enumerate(signature):
        t=kind.lstrip('*')
        emit(f'if at{i}!=0'+'{')
        emit('base:='+offsets[i])
        if kind=='*i32':
            emit('slab.ensure(4,4); p:=unsafe.Pointer(&slab.buf[slab.pos]);slab.pos+=4;*(*unsafe.Pointer)(base)=p;base=p')
        if kind=='*string':
            emit('p:=slab.allocStrSlot();*(*unsafe.Pointer)(base)=p;base=p')
        if t in ('i64','double'):emit(f'*(*uint64)(base)=binary.BigEndian.Uint64(src[at{i}:])')
        elif t=='i32':emit(f'*(*uint32)(base)=binary.BigEndian.Uint32(src[at{i}:])')
        elif t=='enum':emit(f'*(*int64)(base)=int64(int32(binary.BigEndian.Uint32(src[at{i}:])))')
        elif t=='string':emit(f'*(*string)(base)=get(text{i}[0])')
        elif t=='list':
            emit(f'n:=n{i};var values []string')
            emit('if stash!=nil {if data,c:=stash.popSlice(stringElemKey,n);data!=nil{values=unsafe.Slice((*string)(data),c)[:n]}else{values=make([]string,n)}}else{values=lists.alloc(n)}')
            emit(f'for j:=range values{{values[j]=get(text{i}[j])}};*(*[]string)(base)=values')
        elif t=='map':
            emit(f'm:=reuseOrMakeMap[string,string](stash,itemMapKey,n{i}/2)')
            emit(f'for j:=0;j<n{i};j+=2{{m[get(text{i}[j])]=get(text{i}[j+1])}};*(*map[string]string)(base)=m')
        emit('}')
    emit('return pos+1}')
    return checks,'\n'.join(out)

def specialize(repo,mode):
    path=repo/'internal/jit/codec/dec_item.go'
    src=path.read_text().split('// Nothing is committed,')[0]
    recognition,kernel=generate(signature,mode=='linearPack')
    marker='return append(itemPlan(nil), ops[:len(fields)]...)'
    body=sub(src,marker,recognition+marker)+kernel+'\n'
    # Remove dead constants from the test-only interpreter.
    path.write_text('\n'.join(l for l in body.splitlines() if 'itemMaxStrings' not in l and 'itemSpan ' not in l))
    probe=path.parent/'reuse_item_test.go'
    with probe.open('a') as f:f.write((lab/'cases/item_unroll_test.go.txt').read_text())
    subprocess.run(['gofmt','-w',path,probe],check=True)

def prepare(d):
    from snapshot import files,digest
    from harness import inputs
    proof=holdout.restore(d,lab/'row-guard.patch')
    for key in versions[1:]:
        src=d/key
        shutil.copytree(d/'revised',src)
        item_batch.patch(src,'itemSpan')
        if key!='itemSpan':specialize(src,key)
        tree=files(src)
        lib={k:v for k,v in tree.items() if not k.startswith(('tests/','docs/'))}
        proof[key]=dict(complete=digest(tree),library=digest(lib),harness=digest(inputs(tree)))
    need(len(set(x['harness'] for x in proof.values()))==1,'different harness')
    need(len(set(x['library'] for x in proof.values()))==6,'missing builds')
    previous=json.loads((lab/'raw/controls/items/builds.json').read_text())['sources']
    for v in ('revised','itemSpan'):need(previous[v]==proof[v],v)
    return proof

def precheck(d,folder,plan):
    item_batch.inspect(d,folder,plan,['release8',*versions])
    for name in versions[2:]:
        out=folder/(name+'-check.log')
        cmd=['go','test','-mod=readonly','-count=2','-gcflags=all=-d=checkptr=2','-v',
             '-run','^TestReuseItem','./internal/jit/codec']
        with out.open('w') as f:r=subprocess.run(cmd,cwd=d/name,stdout=f,stderr=subprocess.STDOUT)
        if r.returncode:print(out.read_text()[-1300:])
        r.check_returncode()

def verify(folder):
    p,raw=read(folder)
    need(p['versions'].split(',')==versions and p['config']==item_batch.config() and p['ops']==ops,folder)
    if not p['smoke']:
        need(p['profiles'].split(',')==shapes and p['rounds']==6 and p['scale']==5 and
             p['seeds']==','.join(map(str,seeds)),folder)
    baseline=item_batch.checks(lab/'raw/controls/items/revised-edges.log')
    for name in ['release8',*versions]:
        need(item_batch.checks(folder/(name+'-edges.log'))==baseline,(folder,name))
    for name in versions[2:]:
        for suffix,n in [('unit',1),('check',2)]:
            lines=(folder/(name+'-'+suffix+'.log')).read_text().splitlines()
            for case in ['TestReuseItemProbe','TestReuseItemOffsets']:
                need('PASS' in lines and sum(s.startswith('--- PASS: '+case+' ') for s in lines)==n,(name,suffix,case))
    return len(raw)

if __name__=='__main__':
    from guard_parts import bench
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('out',type=Path)
    p.add_argument('--smoke',action='store_true')
    p.add_argument('--resume',action='store_true')
    p.add_argument('--cpu',type=int,default=min(os.sched_getaffinity(0)))
    a=p.parse_args()
    if a.cpu not in os.sched_getaffinity(0):p.error('invalid CPU')
    bench(a.out.resolve(),a.cpu,a.smoke,a.resume,versions=versions,shapes=shapes,seeds=seeds,config=item_batch.config,
          prepare=prepare,inspect=precheck,smoke_count=1,scale=5,ops=ops)
    print('PASS unrolled item readers',verify(a.out))
