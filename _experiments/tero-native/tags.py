from create import *

def tags(code,mode):
    tag='if slab.reusable && cnt >= 16 {'
    assert code.count(tag)==1
    head="""if cnt <= 8 {
        v:=unsafe.Slice((*string)(elemBase),cnt)
        if used:=tryShortList(buf[ctx.IC:],v,slab);used!=0 {
            ctx.IC+=int64(used)
            ctx.SlabPos=int64(slab.pos)
            top.Counter=0
            decodedInGo=true
        }
    } else """
    body="""
// Finish short, slab-resident lists during allocation. Reject without
// committing any state if the JIT needs to handle even one element.
func tryShortList(src []byte, dst []string, slab *noscanSlab) int {
    var ends [8]uint16
    p,total:=0,0
    for i:=range dst {
        if len(src)-p<4 {return 0}
        n:=int(binary.BigEndian.Uint32(src[p:]))
        total+=n
        p+=4+n
        if p>len(src) || n>defaultSlabSize/2 {return 0}
        ends[i]=uint16(p)
    }
    if total>len(slab.buf)-slab.pos{return 0}
    v:=slab.buf[slab.pos:slab.pos+total]
    slab.pos+=total
    start:=0
    for i:=range dst {
        end:=int(ends[i])
        n:=copy(v,src[start+4:end])
        if n==0 {dst[i]=""} else {dst[i]=unsafe.String(unsafe.SliceData(v),n)}
        v=v[n:]
        start=end
    }
    return p
}
"""
    if mode=='trio':
        head=head.replace('cnt <= 8','cnt == 3')
        body=body[:body.index('    var ends')]+"""
        if len(src)<12{return 0}
        limit:=len(src)-12
        a:=int(binary.BigEndian.Uint32(src))
        if a>limit{return 0}
        b:=int(binary.BigEndian.Uint32(src[4+a:]))+a
        if b>limit{return 0}
        c:=int(binary.BigEndian.Uint32(src[8+b:]))+b
        if c>limit || c>defaultSlabSize/2 || c>len(slab.buf)-slab.pos {return 0}
        v:=slab.buf[slab.pos:slab.pos+c]
        slab.pos+=c
        copy(v[:a],src[4:4+a])
        copy(v[a:b],src[8+a:8+b])
        copy(v[b:c],src[12+b:12+c])
        s:=unsafe.String(unsafe.SliceData(v),c)
        dst[0],dst[1],dst[2]=s[:a],s[a:b],s[b:c]
        return c+12
}
"""
    elif mode=='tiny':
        body=body[:body.index('    var ends')]+"""
        saved:=slab.pos
        p:=0
        for i:=range dst {
            if len(src)-p<4 {slab.pos=saved;return 0}
            n:=int(binary.BigEndian.Uint32(src[p:]))
            p+=4
            if n>len(src)-p || n>defaultSlabSize/2 || n>len(slab.buf)-slab.pos {slab.pos=saved;return 0}
            dst[i]=slab.allocString(src[p:p+n])
            p+=n
        }
        return p
}
"""
        # Partial copies on miss are not safe. Delay all writes.
        body=body.replace("saved:=", "var tmp [8]string; saved:=").replace("dst[i]=","tmp[i]=").replace("return p","copy(dst,tmp[:len(dst)]);return p")
    return code.replace(tag,head+tag)+body

if __name__=="__main__":
    for name in sys.argv[1:]:
        p=load(name)
        code=(d/'base/internal/jit/codec/dec_runtime.go').read_text()
        code=tags(hotdecode(code,'tight'),name)
        (p/'dec_runtime.go').write_text(code)
        subprocess.run(['gofmt','-w',p/'dec_runtime.go'],check=True)
        build(name)
