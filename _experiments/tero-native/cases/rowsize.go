//go:build amd64 || arm64

package codec

import (
    "unsafe"
    "github.com/cloudwego/frugal/internal/defs"
)

type sizeColumn struct { off uintptr; scan byte; cost int }
type listSizing struct {
    fixed int
    attrs uintptr
    optional bool
    fields []sizeColumn
}

const (
    sizeScalarPtr = iota
    sizeTextPtr
    sizeTextList
    sizeText
)

func listPlan(t *defs.Type) *listSizing {
    if t.T!=defs.T_pointer || t.V.T!=defs.T_struct {return nil}
    fs,err:=defs.ResolveFields(t.V.S)
    if err!=nil || len(fs)>48 {return nil}
    plan:=&listSizing{fixed:1}
    found:=false
    for _,f:=range fs {
        if n:=fixedFieldWireSize(f);n!=0 {
            plan.fixed+=int(n)
            continue
        }
        x:=sizeColumn{off:uintptr(f.F)}
        switch f.Type.T {
        case defs.T_map:
            if found || f.Type.K.T!=defs.T_string || f.Type.V.T!=defs.T_string{return nil}
            plan.attrs=x.off
            plan.optional=f.Spec==defs.Optional
            found=true
            continue
        case defs.T_pointer:
            if f.Spec!=defs.Optional {return nil}
            switch f.Type.V.T {
            case defs.T_string:
                x.scan=sizeTextPtr
            case defs.T_bool,defs.T_i8,defs.T_i16,defs.T_i32,defs.T_i64,defs.T_double,defs.T_enum:
                x.scan=sizeScalarPtr
                x.cost=3+int(fixedWireSize[f.Type.V.Tag()])
            default:return nil
            }
        case defs.T_list:
            if f.Type.V.T!=defs.T_string || f.Spec!=defs.Optional {return nil}
            x.scan=sizeTextList
        case defs.T_string:
            if f.Spec==defs.Optional && f.Default.IsValid(){return nil}
            x.scan=sizeText
        default:return nil
        }
        plan.fields=append(plan.fields,x)
    }
    if !found{return nil}
    return plan
}

// Replace a completed list loop only after confirming that the compiler
// emitted a direct string map operation and did not defer the child.
func (c *encCompiler) useListPlan(plan *listSizing, marker, loop int) {
    match:=-1
    for i:=loop;i<len(c.ir.ins);i++{
        in:=c.ir.ins[i]
        switch in.op{
        case eMeasureMap:
            if match!=-1 || c.ir.maps[in.iv].fast!=mapFastStrStr {return}
            match=i
        case eMapList,eEncodeDefer:return
        }
    }
    if match==-1{return}
    c.ir.sizing=append(c.ir.sizing,plan)
    c.ir.ins[marker]=encInstr{op:eMapList,iv:-int64(len(c.ir.sizing))}
    LOOP
}
func listMapSize(m map[string]string,pair *stringMapPair)int {
    if len(m)==2 {
        if keys,a,b:=pair.lookup(m);keys!=nil {
            return 22+len(keys.first)+len(keys.second)+len(a)+len(b)
        }
    }
    left:=len(m)
    n:=6+8*left
    for k,v:=range m {
        n+=len(k)+len(v)
        left--
        if left==0{break}
    }
    return n
}
func listTextCost(ss []string) int {
    if ss==nil{return 0}
    z:=8+len(ss)*4
    for i:=range ss{z+=len(ss[i])}
    return z
}
func (p *listSizing) measure(rows []unsafe.Pointer, pair *stringMapPair)int{
    n:=0
    FAST
    for _,p0:=range rows{
        if p0==nil{
            EMPTY
            continue
        }
        m:=*(*map[string]string)(unsafe.Add(p0,p.attrs))
        if m!=nil||!p.optional {
            n+=HEADER+listMapSize(m,pair)
        }
        ROW
    }
    return n
}
