from create import *
from chunk import patch
def stride(p,g):
    orig=d/'base/internal/jit/codec'
    (p/'dec_runtime.go').write_text((orig/'dec_runtime.go').read_text())
    patch(p,g)
    (p/'../vm/trampoline.go').write_text((orig/'../vm/trampoline.go').read_text())
    f=p/'dec_runtime.go'
    code=f.read_text()
    a=code.index("case vm.ExitNextBlock:")
    b=code.index("case vm.ExitDecodeMap:",a)
    code=code[:a]+code[b:]
    code=code.replace("idx := appendObj(elemBase)", """idx := appendObj(elemBase)
        if sd.chunk && cnt>pointerBlockSize {
            pointers:=unsafe.Slice((**byte)((*sliceHeader)(dst).data),cnt)
            for i:=(cnt-1)%pointerBlockSize+1;i<cnt;i+=pointerBlockSize {
                appendObj(unsafe.Pointer(pointers[i]))
            }
        }""")
    f.write_text(code)
    x=p/'emit_x64.go'
    s=x.read_text()
    i=s.index('if in.aux != 0 {',s.index('case dListNext:'))
    j=s.index('p.ADDQ(in.iv',i)
    k=s.index('p.SUBQ(int64(1)',j)
    s=s[:i]+"""var advanced *x86_64.Label
    if in.aux!=0 {
        cont:=g.newLabel("dlstride")
        advanced=g.newLabel("dladv")
        p.TESTQ(int64(in.aux),x86_64.RCX)
        p.JNZ(cont)
        p.MOVQ(xPtr(x86_64.RDX,vm.DecFrameWP),x86_64.RAX)
        p.MOVQ(xPtr(x86_64.RAX,8),x86_64.RDX)
        p.SUBQ(x86_64.RCX,x86_64.RDX)
        p.MOVQ(xPtr(x86_64.RAX,0),x86_64.RAX)
        p.MOVQ(xSib(x86_64.RAX,x86_64.RDX,8,0),x86_64.R8)
        p.ADDL(int64(1),x86_64.R9d)
        p.JMP(advanced)
        p.Link(cont)
    }
    """+s[j:k]+"""if advanced!=nil {p.Link(advanced)}
    """+s[k:]
    x.write_text(s)
    a=p/'emit_a64.go'
    s=a.read_text()
    i=s.index('if in.aux != 0 {',s.index('case dListNext:'))
    j=s.index('g.a.addImm(d64WP',i)
    k=s.index('// Cooperative yield',j)
    s=s[:i]+"""var advanced int
    if in.aux!=0 {
        cont:=g.a.newLabel()
        advanced=g.a.newLabel()
        g.a.movImm(aX2,uint64(in.aux))
        g.a.andReg(aX2,aX1,aX2)
        g.a.cbnz(aX2,cont)
        g.a.ldr(aX2,aX9,vm.DecFrameWP)
        g.a.ldr(aX3,aX2,8)
        g.a.subReg(aX3,aX3,aX1)
        g.a.ldr(aX2,aX2,0)
        g.a.lslImm(aX3,aX3,3)
        g.a.ldrReg(d64WP,aX2,aX3)
        g.a.addImm(d64OBJ,d64OBJ,1,aX7)
        g.a.movImm(aX2,0xffffffff)
        g.a.andReg(d64OBJ,d64OBJ,aX2)
        g.a.b(advanced)
        g.a.bind(cont)
    }
    """+s[j:k]+"""if in.aux!=0 {g.a.bind(advanced)}
    """+s[k:]
    a.write_text(s)
    if g>8:
        i=p/'ir.go'
        s=i.read_text().replace('[9]atomic.Pointer[reflect.Type]', '[17]atomic.Pointer[reflect.Type]').replace('if n <= 8 {\n\t\tp := c.arr[n]', 'if n <= 16 {\n\t\tp := c.arr[n]')
        assert '[17]atomic.Pointer[reflect.Type]' in s
        i.write_text(s)
    subprocess.run(['gofmt','-w',f,x,a,p/'ir.go'],check=True)
if __name__=="__main__":
    for name in sys.argv[1:]:
        p=load(name)
        stride(p,int(name[1:]))
        build(name)
