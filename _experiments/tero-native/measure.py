from create import *
from enc import isolate, split
def changeq(p,size=16):
    f=p/'../vm/ctx.go'
    s=(d/'base/internal/jit/vm/ctx.go').read_text()
    s=s.replace('EncInlineStackCap = 8',f'EncInlineStackCap = 8\nEncMapSlots = {size}')
    s=s.replace('InlineStack [EncInlineStackCap]EncFrame','''InlineStack [EncInlineStackCap]EncFrame
        NumMaps int64
        Maps [EncMapSlots]uintptr''')
    s=s.replace('EncOffInlineStack = 112','EncOffInlineStack = 112\nEncOffNumMaps=EncOffInlineStack+EncFrameSize*EncInlineStackCap\nEncOffMaps=EncOffNumMaps+8')
    s=s.replace('mustEq("PtrWrite.Size"', '''mustEq("EncodeCtx.NumMaps",unsafe.Offsetof(ec.NumMaps),EncOffNumMaps)
    mustEq("EncodeCtx.Maps",unsafe.Offsetof(ec.Maps),EncOffMaps)
    mustEq("PtrWrite.Size"''')
    f.write_text(s)
    x=p/'emit_x64.go'
    s=(d/'base/internal/jit/codec/emit_x64.go').read_text()
    pos=s.index('exit := int64(vm.ExitMeasureMap)')
    x.write_text(s[:pos]+"""if in.op==eMeasureMap && g.ir.maps[in.iv].fast==mapFastStrStr && g.ir.maps[in.iv].inList {
        g.flushAll()
        lNext:=g.newLabel("mmnext")
        lRes:=g.newLabel("mmres")
        p.MOVQ(xPtr(x86_64.R15,vm.EncOffNumMaps),x86_64.RAX)
        p.MOVQ(xPtr(x86_64.R8,0),x86_64.RCX)
        p.MOVQ(x86_64.RCX,xSib(x86_64.R15,x86_64.RAX,8,vm.EncOffMaps))
        p.ADDQ(int64(1),x86_64.RAX)
        p.MOVQ(x86_64.RAX,xPtr(x86_64.R15,vm.EncOffNumMaps))
        p.CMPQ(int64(vm.EncMapSlots),x86_64.RAX)
        p.JB(lNext)
        g.emitVMExit(vm.ExitYield,lRes)
        p.Link(lRes)
        g.emitLoadCtx()
        p.Link(lNext)
        break
    }
    """+s[pos:])
    a=p/'emit_a64.go'
    s=(d/'base/internal/jit/codec/emit_a64.go').read_text()
    pos=s.index('exit := uint64(vm.ExitMeasureMap)')
    a.write_text(s[:pos]+"""if in.op==eMeasureMap && g.ir.maps[in.iv].fast==mapFastStrStr && g.ir.maps[in.iv].inList {
        lNext:=g.a.newLabel()
        lRes:=g.a.newLabel()
        g.a.ldr(aX1,e64CTX,vm.EncOffNumMaps)
        g.a.ldr(aX2,e64WP,0)
        g.a.lslImm(aX3,aX1,3)
        g.a.addReg(aX3,e64CTX,aX3)
        g.a.str(aX2,aX3,vm.EncOffMaps)
        g.a.addImm(aX1,aX1,1,aX7)
        g.a.str(aX1,e64CTX,vm.EncOffNumMaps)
        g.a.cmpImm(aX1,vm.EncMapSlots,aX7)
        g.a.bCond(aLO,lNext)
        g.emitVMExit(vm.ExitYield,lRes)
        g.a.bind(lRes)
        g.emitLoadCtx()
        g.a.bind(lNext)
        break
    }
    """+s[pos:])
    r=p/'enc_runtime.go'
    s=r.read_text()
    at='exit := vm.Enter(pc, unsafe.Pointer(&ctx))'
    s=s.replace(at,at+"""
        if ctx.NumMaps!=0 {
            ctx.Pos+=int64(measurePending(ctx.Maps[:ctx.NumMaps],&pair))
            ctx.NumMaps=0
        }""",1)
    s+="""
// Only measure mode collects map values. Each input remains rooted by
// its caller for the lifetime of runEncode, including these lookups.
func measurePending(values []uintptr, pair *stringMapPair) int {
    n:=0
    for _,raw:=range values {
        m:=*(*map[string]string)(unsafe.Pointer(&raw))
        if len(m)==2 {
            if keys,x,y:=pair.lookup(m);keys!=nil {
                n+=22+len(keys.first)+len(x)+len(keys.second)+len(y)
                continue
            }
        }
        n+=measureStringMap(m)
    }
    return n
}
"""
    r.write_text(s)
    subprocess.run(['gofmt','-w',x,a,f,r],check=True)

def addprefix(code):
    code=code.replace('type shortMapKeys struct{ first, second string }','''type shortMapKeys struct{
        first, second string
        left,right uint64
    }''')
    code=code.replace('// Long keys are valid', '''keys.left=shortPrefix(keys.first)
    keys.right=shortPrefix(keys.second)
    // Long keys are valid''')
    code=code.replace('pos, err := writeStringEntry(buf, 6, keys.first, x)','''if len(keys.first)<=4 && len(keys.second)<=4 && len(buf)>=22+len(keys.first)+len(x)+len(keys.second)+len(y) {
        pos:=writePrefix(buf,6,keys.left,len(keys.first),x)
        return writePrefix(buf,pos,keys.right,len(keys.second),y),nil
    }
    pos, err := writeStringEntry(buf, 6, keys.first, x)''')
    code+="""
func shortPrefix(k string)uint64{
    var prefix [8]byte
    binary.BigEndian.PutUint32(prefix[:],uint32(len(k)))
    copy(prefix[4:],k)
    return binary.LittleEndian.Uint64(prefix[:])
}
func writePrefix(buf []byte,p int,k uint64,n int,v string)int{
    binary.LittleEndian.PutUint64(buf[p:],k)
    p+=4+n
    binary.BigEndian.PutUint32(buf[p:],uint32(len(v)))
    return p+4+copy(buf[p+4:],v)
}
"""
    assert 'pos:=writePrefix' in code
    return code

def customize(v):
    p=load(v)
    r=p/'enc_runtime.go'
    s=(d/'directsplit/internal/jit/codec/enc_runtime.go').read_text()
    if 'prefix' in v:s=addprefix(s)
    r.write_text(s)
    subprocess.run(['gofmt','-w',r],check=True)
    if v.startswith('q'):changeq(p,int(v.split('prefix')[0][1:]))
    return p

if __name__=='__main__':
    for v in sys.argv[1:]:
        customize(v)
        build(v)
