from create import *
from tags import tags
from chunk import patch
from stride import stride

def fuse(repo):
    f=repo/'dec_runtime.go'
    code=f.read_text()
    place='sd := &prog.slices[ctx.Arg0]'
    code=code.replace(place,place+'\nctx.Arg2=0')
    a=code.index('if used := tryShortList(')
    z=code.index('decodedInGo = true',a)+len('decodedInGo = true')
    code=code[:z]+"""
    if sd.follow != nil {
        rest:=buf[ctx.IC:]
        if len(rest)>=25 && rest[0]==byte(defs.T_map) && binary.BigEndian.Uint16(rest[1:])==sd.followID {
            if m,n:=tryTwoStrings(rest[3:],slab,stash,sd.follow.rtKey); n!=0 {
                ctx.IC+=int64(n+3)
                ctx.SlabPos=int64(slab.pos)
                ctx.ST--
                ctx.ObjOff=uint32(int64(ctx.ObjOff)+sd.followDelta)
                here:=unsafe.Add(objs[ctx.ObjIdx],uintptr(ctx.ObjOff))
                *(*map[string]string)(here)=m
                ctx.WP=uintptr(here)
                ctx.Arg2=1
            }
        }
    }
    """+code[z:]
    f.write_text(code)
    i=repo/'ir.go'
    s=i.read_text()
    s=s.replace('type sliceAllocDesc struct {','''type sliceAllocDesc struct {
    follow *mapDesc
    followID uint16
    followDelta int64''')
    s=s.replace('func optimizeDecIR(ir *decIR) {','''func optimizeDecIR(ir *decIR) {
    // The element loop must be the ordinary copying string loop. Only
    // skip a literal field header, balanced seeks and one map operation.
    for i,in:=range ir.ins {
        if in.op!=dAllocSlice {continue}
        sd:=&ir.slices[in.iv]
        if sd.kind!=sliceAllocString {continue}
        t:=ir.ins[i+1:]
        if len(t)<7 || t[0].op!=dListIfZero || t[1].op!=dStr || t[1].aux!=0 || t[2].op!=dListNext || t[3].op!=dPop {continue}
        j:=4
        delta:=int64(0)
        if t[j].op==dSeek {delta=t[j].iv;j++}
        if t[j].op!=dExpectHdr || t[j].uv!=int32(defs.T_map) {continue}
        id:=uint16(t[j].iv)
        j++
        if t[j].op==dSeek {delta+=t[j].iv;j++}
        if j>=len(t) || t[j].op!=dDecodeMap {continue}
        md:=ir.maps[t[j].iv]
        if md.fast!=mapFastStrStr {continue}
        sd.follow,sd.followID,sd.followDelta=md,id,delta
        ir.ins[i].to=i+j+2
    }''')
    s=s.replace("case dGoto, dListIfZero,","case dAllocSlice:return i.to>0\ncase dGoto, dListIfZero,")
    i.write_text(s)
    x=repo/'emit_x64.go'
    s=x.read_text()
    k=s.index('case dListIfZero:',s.index('case dAllocSlice:'))
    x.write_text(s[:k]+"""if in.to>0 {
        p.CMPQ(int64(0),xPtr(x86_64.R15,vm.DecOffArg2))
        p.JNE(g.lbl[in.to])
    }
    """+s[k:])
    a=repo/'emit_a64.go'
    s=a.read_text()
    k=s.index('case dListIfZero:',s.index('case dAllocSlice:'))
    a.write_text(s[:k]+"""if in.to>0 {
        g.a.ldr(aX1,d64CTX,vm.DecOffArg2)
        g.a.cbnz(aX1,g.lbl[in.to])
    }
    """+s[k:])
    subprocess.run(['gofmt','-w',i,f,x,a],check=True)

def fused(v,name='',chunked=''):
    repo=load(v)
    for f in ['ir.go','dec_runtime.go','emit_x64.go','emit_a64.go','../vm/trampoline.go']:
        (repo/f).write_text((d/'base/internal/jit/codec'/f).read_text())
    if chunked:
        if chunked.startswith('c'):patch(repo,int(chunked[1:]))
        else:stride(repo,int(chunked[1:]))
    f=repo/'dec_runtime.go'
    s=hotdecode(f.read_text(),'tight')
    s=tags(s,'trio')
    f.write_text(s)
    subprocess.run(['gofmt','-w',f],check=True)
    if name!='off':fuse(repo)
    return repo

if __name__=='__main__':
    for v in sys.argv[1:]:
        fused(v,chunked=v.replace('fuse',''))
        build(v)
