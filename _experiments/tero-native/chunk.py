from create import *

def patch(repo,size):
    assert size in (4,8,16,32)
    base=d/"base/internal/jit/codec"
    def put(p,s):
        f=repo/p
        f.write_text(s)
        subprocess.run(["gofmt","-w",f],check=True)
    def update(path,before,after):
        s=(base/path).read_text()
        assert s.count(before)==1
        put(path,s.replace(before,after))
    update("../vm/trampoline.go","ExitAllocLargeStr = 32","ExitAllocLargeStr = 32\nExitNextBlock = 33")
    si=(base/"ir.go").read_text()
    si=si.replace("type sliceAllocDesc struct {",f"""const pointerBlockSize = {size}

type sliceAllocDesc struct {{
    chunk bool""")
    sign='desc.kind = sliceAllocPtrStruct'
    assert si.count(sign)==1
    si=si.replace(sign,sign+"""
        if fields,err:=defs.ResolveFields(et.V.S);err==nil {
            for _,f:=range fields {
                if f.Type.T==defs.T_map {desc.chunk=true;break}
            }
        }""")
    si=si.replace('c.ir.emit(decInstr{op: dListNext, iv: int64(desc.elemSize), to: loop})','''var chunkMask int32
    if desc.chunk {chunkMask=pointerBlockSize-1}
    c.ir.emit(decInstr{op: dListNext, iv: int64(desc.elemSize), aux:chunkMask, to: loop})''')
    put('ir.go',si)
    x='p.MOVQ(x86_64.RCX, xPtr(x86_64.RDX, vm.DecFrameCounter))'
    update("emit_x64.go",x,x+'''
    if in.aux!=0 {
        lCont:=g.newLabel("dlcont")
        p.TESTQ(int64(in.aux),x86_64.RCX)
        p.JNZ(lCont)
        g.emitVMExit(vm.ExitNextBlock,lRes)
        p.Link(lCont)
    }''')
    a='g.a.str(aX1, aX9, vm.DecFrameCounter)\n\t\tg.a.addImm(d64WP, d64WP, in.iv, aX7)'
    update("emit_a64.go",a,'''g.a.str(aX1, aX9, vm.DecFrameCounter)
    if in.aux!=0 {
        lCont:=g.a.newLabel()
        lBlock:=g.a.newLabel()
        g.a.movImm(aX2,uint64(in.aux))
        g.a.andReg(aX2,aX1,aX2)
        g.a.cbnz(aX2,lCont)
        g.emitVMExit(vm.ExitNextBlock,lBlock)
        g.a.bind(lBlock)
        g.emitLoadCtx()
        g.a.b(g.lbl[in.to])
        g.a.bind(lCont)
    }
    g.a.addImm(d64WP,d64WP,in.iv,aX7)''')
    dec=(repo/'dec_runtime.go').read_text()
    i=dec.index('// Batch-allocate ONE contiguous')
    j=dec.index('var ptrsData',i)
    dec=dec[:i]+dec[j:]
    i=dec.index('for i := 0; i < cnt; i++ {',i)
    j=dec.index('sh := (*sliceHeader)(dst)',i)
    dec=dec[:i]+'''sd.fillPointers(ptrsSlice)
    '''+dec[j:]
    dec=dec.replace('elemBase = backingPtr','elemBase = ptrsSlice[0]',1)
    sign='case vm.ExitDecodeMap:'
    dec=dec.replace(sign,'''case vm.ExitNextBlock:
        // The Go barrier queue was drained on exit. Reuse the previous
        // block's root slot while the typed pointer slice owns all blocks.
        frame:=&getStackSlice()[ctx.ST-1]
        elements:=*(*[]unsafe.Pointer)(unsafe.Add(objs[frame.ObjIdx],uintptr(frame.ObjOff)))
        block:=elements[len(elements)-int(frame.Counter)]
        objs[ctx.ObjIdx]=block
        ctx.ObjOff=0
        ctx.WP=uintptr(block)
        pc=prog.entryPC+uintptr(ctx.ResumeOff)

    '''+sign,1)
    dec+="""
// A partial first block lets the JIT recognize transitions from the
// remaining element count without adding state to its stack frames.
func (sd *sliceAllocDesc) fillPointers(items []unsafe.Pointer) {
    n:=len(items)
    if sd.chunk {n=(n-1)%pointerBlockSize+1}
    for {
        p:=sd.backing.alloc(n)
        for i:=range items[:n] {items[i]=unsafe.Add(p,uintptr(i)*sd.elemSize)}
        items=items[n:]
        if len(items)==0 {return}
        n=pointerBlockSize
    }
}
"""
    put("dec_runtime.go",dec)

if __name__=="__main__":
    for name in sys.argv[1:]:
        p=load(name)
        (p/'dec_runtime.go').write_text((d/'base/internal/jit/codec/dec_runtime.go').read_text())
        patch(p,int(name[1:]))
        build(name)

