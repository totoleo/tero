"""Separate costs of list validation, reuse and leaf dispatch in the i32 shape."""
from create import *
def fresh(v):
    root=d/v
    if not root.exists():shutil.copytree(d/'eager',root)
    f=root/'internal/jit/codec/dec_runtime.go'
    s=(d/'eager'/f.relative_to(root)).read_text()
    key="row, pos, err = readPtrStructSlice(md, prog, nil, 0, buf, pos, slab, child, depth, stash)"
    assert s.count(key)==1
    if v=='headerRow':
        start=s.index('func readPtrStructSlice(')
        stop=s.index('var ptrs []unsafe.Pointer',start)
        header=s[start:s.index('{',start)].replace('readPtrStructSlice','readStructItems').replace('stash *reuseStash)','stash *reuseStash, cnt int)')
        s=s[:stop]+"""return readStructItems(md,vProg,block,remaining,buf,pos,slab,child,depth,stash,cnt)
}
"""+header+"{\n"+s[stop:]
        s=s.replace(key,'row,pos,err=readStructItems(md,prog,nil,0,buf,pos+5,slab,child,depth,stash,count)')
    elif v in ('freshRow','freshLeaf'):
        start=s.rindex('case mapFastI32ListRef:',0,s.index(key))
        p=s.index(key)
        scoped=s[start:p].replace('var prog *decProg','var prog *decProg\nvar stride uintptr').replace('child = cur.getChild(depth)','child = cur.getChild(depth)\nstride=md.v.V.V.S.Size()')
        s=s[:start]+scoped+s[p:]
        s=s.replace(key,'if stash==nil {row,pos,err=readFreshRow(md.vBacking,prog,count,buf,pos+5,slab,child,depth,stride)}else{'+key+'}')
        extra='''
func readFreshRow(backing *smallArrCache,prog *decProg,count int,buf []byte,pos int,slab *noscanSlab,child *decCtxBuf,depth int,stride uintptr)([]unsafe.Pointer,int,error){
    out:=make([]unsafe.Pointer,count)
    base:=backing.alloc(count)
    for i:=range out{
        ep:=unsafe.Add(base,uintptr(i)*stride)
        n,err:=runDecode(prog,buf[pos:],ep,slab,child,depth+1,nil)
        if err!=nil{return nil,pos+n,err}
        pos+=n
        out[i]=ep
    }
    return out,pos,nil
}
'''
        if v=='freshLeaf':
            extra=extra.replace('n,err:=runDecode(','''if prog.canStop && pos < len(buf) && buf[pos]==0 {
                pos++
                out[i]=ep
                continue
            }
            if prog.leaf.pc!=0 {
                if n:=prog.leaf.try(buf[pos:],ep,slab);n>0{
                    pos+=n
                    out[i]=ep
                    continue
                }
            }
            n,err:=runDecodeVM(''')
        s+=extra
    else:raise ValueError(v)
    f.write_text(s)
    subprocess.run(['gofmt','-w',f],check=True)
    build(v)
if __name__=='__main__':
    for v in ['headerRow','freshRow','freshLeaf']: fresh(v)
