from create import *
from combine import combo

def rows(name,size):
    repo=combo(name,'trio','directsplit')
    i=repo/'ir.go'
    f=repo/'dec_runtime.go'
    r=repo/'eager_rows.go'
    r.write_text((e/'cases/row.go').read_text().replace('BLOCK',str(size)))
    s=i.read_text()
    s=s.replace('type sliceAllocDesc struct {','type sliceAllocDesc struct {\n rows []rowField')
    marker='c.compileOne(sp, loopElem, 0)'
    assert s.count(marker)==1
    s=s.replace(marker,marker+"""
    if desc.kind==sliceAllocPtrStruct && (c.ir.ins[loop].op==dPush || c.ir.ins[loop].op==dNop){
        c.ir.slices[idx].rows=planRows(et.V.S)
    }""")
    i.write_text(s)
    s=f.read_text()
    a=s.index('backingPtr := sd.backing.alloc(cnt)')
    b=s.index('var ptrsData',a)
    s=s[:a]+s[b:]
    a=s.index('for i := 0; i < cnt; i++ {',a)
    b=s.index('elemBase = backingPtr',a)+len('elemBase = backingPtr')
    s=s[:a]+"""
        sh:=(*sliceHeader)(dst)
        sh.data,sh.len,sh.cap=ptrsData,cnt,ptrsCap
        if stash==nil && sd.rows!=nil {
            rows,n:=sd.fillRows(buf[ctx.IC:],ptrsSlice,slab,&stringLists)
            ctx.IC+=int64(n)
            cnt-=rows
            if cnt==0 {
                decodedInGo=true
                top.Counter=0
            } else {
                elemBase=ptrsSlice[rows]
            }
            slabBase=unsafe.Pointer(unsafe.SliceData(slab.buf))
            ctx.SlabPtr=uintptr(slabBase)
            ctx.SlabPos=int64(slab.pos)
            ctx.SlabCap=int64(len(slab.buf))
            syncStrSlabCtx(ctx,slab)
        } else {
            elemBase=sd.backing.alloc(cnt)
            for i:=range ptrsSlice{ptrsSlice[i]=unsafe.Add(elemBase,uintptr(i)*sd.elemSize)}
        }"""+s[b:]
    s=s.replace(' || n > len(s.buf)-s.pos {\n\t\treturn nil, 0\n\t}\n\tout := s.buf[s.pos : s.pos+n]', ' {\n\t\treturn nil, 0\n\t}\n if n>len(s.buf)-s.pos{return nil,0}\n\tout := s.buf[s.pos : s.pos+n]')
    # Supply the same helper but allow it to advance to another slab on a hit in a row.
    for sig,old,new in [('tryTwoStrings','if n>len(s.buf)-s.pos{return nil,0}','if n>len(s.buf)-s.pos{s.ensure(n,1)}'),('tryShortList',' || c > len(slab.buf)-slab.pos','')]:
        k=s.index('func '+sig+'(')
        j=s.index('\n}',k)+2
        fn=s[k:j]
        if old not in fn:raise RuntimeError(fn[:370])
        fn=fn.replace(old,new).replace(sig,'row'+sig)
        if sig=='tryShortList':fn=fn.replace('v := slab.buf[slab.pos : slab.pos+c]', 'if c>len(slab.buf)-slab.pos{slab.ensure(c,1)};v := slab.buf[slab.pos : slab.pos+c]')
        s+='\n'+fn+'\n'
    f.write_text(s)
    r.write_text(r.read_text().replace('tryTwoStrings','rowtryTwoStrings').replace('tryShortList','rowtryShortList'))
    subprocess.run(['gofmt','-w',r,f,i],check=True)
    return repo

if __name__=='__main__':
    for v in sys.argv[1:]:
        rows(v,int(v[3:]))
        build(v)
