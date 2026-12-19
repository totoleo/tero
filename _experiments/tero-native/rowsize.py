"""Compile table columns once per list, or fold other field sizes into the same Go loop."""
from create import *
fields="""
n+=p.fixed
for i:=range p.fields {
    f:=&p.fields[i]
    v:=unsafe.Add(p0,f.off)
    switch f.scan {
    case sizeScalarPtr:
        if *(*unsafe.Pointer)(v)!=nil { n+=f.cost }
    case sizeTextPtr:
        if s:=*(**string)(v);s!=nil { n+=7+len(*s) }
    case sizeText:n+=7+len(*(*string)(v))
    case sizeTextList:n+=listTextCost(*(*[]string)(v))
    }
}
"""
fast="""
if len(p.fields)==3 && p.fields[0].scan==sizeTextPtr && p.fields[1].scan==sizeScalarPtr && p.fields[2].scan==sizeTextList {
    text,scalar,list:=p.fields[0].off,p.fields[1],p.fields[2].off
    for _,src:=range rows {
        if src==nil{n++;continue}
        n+=p.fixed
        if s:=*(**string)(unsafe.Add(src,text));s!=nil{n+=7+len(*s)}
        if *(*unsafe.Pointer)(unsafe.Add(src,scalar.off))!=nil{n+=scalar.cost}
        n+=listTextCost(*(*[]string)(unsafe.Add(src,list)))
        m:=*(*map[string]string)(unsafe.Add(src,p.attrs))
        if m!=nil||!p.optional {n+=3+listMapSize(m,pair)}
    }
    return n
}
"""
def make(name,mode):
    a=d/name
    shutil.copytree(d/'native',a)
    p=a/'internal/jit/codec'
    r=p/'enc_runtime.go'
    ir=p/'ir.go'
    row=p/'enc_list_sizing.go'
    s=ir.read_text().replace('type encIR struct {','type encIR struct {\n sizing []*listSizing')
    marker='jNil := c.ir.emit(encInstr{op: eIfNil, uv: int32(et.T)})'
    assert marker in s
    s=s.replace(marker,'''var plan *listSizing
    if et.T==defs.T_pointer && et.V.T==defs.T_struct {
        plan=listPlan(et)
    }
    marker:=len(c.ir.ins)
    if plan!=nil{c.ir.emit(encInstr{op:eNop})}
    '''+marker,1)
    end=s.index('c.ir.pin(jEmpty)',s.index(marker))+len('c.ir.pin(jEmpty)')
    ir.write_text(s[:end]+'''
    if plan!=nil{c.useListPlan(plan,marker,loop)}'''+s[end:])
    s=r.read_text().replace('type encProg struct {','type encProg struct {\n sizing []*listSizing').replace('entryPC:     pc,','entryPC:     pc,\n sizing:ir.sizing,')
    marker='case vm.ExitMapList:'
    assert s.count(marker)==1
    s=s.replace(marker,marker+'''
            // Negative indices are reserved for list sizing plans.
            if ctx.Arg0<0 {
                rows:=*(*[]unsafe.Pointer)(jitPtr(ctx.WP))
                ctx.Pos+=int64(prog.sizing[-1-ctx.Arg0].measure(rows,&pair))
                pc=prog.entryPC+uintptr(ctx.ResumeOff)
                continue
            }''')
    r.write_text(s)
    col=mode=='columns'
    code=(e/'cases/rowsize.go').read_text().replace("LOOP","c.ir.ins[match]=encInstr{op:eNop}" if col else "c.ir.ins=c.ir.ins[:marker+1]").replace("EMPTY","" if col else "n++").replace("HEADER","0" if col else "3").replace("ROW","" if col else fields).replace("FAST",fast if mode=='fast' else "")
    row.write_text(code)
    subprocess.run(['gofmt','-w',ir,r,row],check=True)
if __name__=='__main__':
    for arg in sys.argv[1:]:
        v,mode=arg.split(':')
        make(v,mode)
        build(v)

