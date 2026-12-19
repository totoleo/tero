//go:build amd64 || arm64

package codec

import (
    "encoding/binary"
    "reflect"
    "unsafe"
    "github.com/cloudwego/frugal/internal/defs"
)

type rowField struct {
    off uintptr
    header uint32
    kind defs.Tag
    optional, ptr bool
}

func planRows(t reflect.Type) []rowField {
    fs,err:=defs.ResolveFields(t)
    if err!=nil||len(fs)>16{return nil}
    plan:=make([]rowField,0,len(fs))
    stringsList,pair:=false,false
    for _,f:=range fs {
        if f.Opts!=0 {return nil}
        r:=rowField{off:uintptr(f.F),header:uint32(f.Type.Tag())<<16|uint32(f.ID),optional:f.Spec==defs.Optional}
        ft:=f.Type
        if ft.T==defs.T_pointer {
            ft=ft.V
            r.ptr=true
            if ft.T!=defs.T_i32 && ft.T!=defs.T_string{return nil}
        }
        r.kind=ft.T
        switch ft.T {
        case defs.T_string,defs.T_i32,defs.T_i64,defs.T_double,defs.T_enum,defs.T_i8,defs.T_i16:
        case defs.T_list:
            if ft.S!=reflect.TypeOf([]string{}){return nil}
            stringsList=true
        case defs.T_map:
            if ft.S!=reflect.TypeOf(map[string]string{}){return nil}
            pair=true
        default:return nil
        }
        plan=append(plan,r)
    }
    if !stringsList || !pair {return nil}
    return plan
}

func readRow(fs []rowField,b []byte,p unsafe.Pointer,s *noscanSlab,lists *stringListBlock)int{
    pos:=0
    for _,f:=range fs {
        if len(b)-pos<4 || binary.BigEndian.Uint32(b[pos:])>>8!=f.header{
            if f.optional {continue}
            return 0
        }
        pos+=3
        dst:=unsafe.Add(p,f.off)
        t:=b[pos:]
        switch f.kind {
        case defs.T_i64,defs.T_double:
            if len(t)<8{return 0}
            *(*uint64)(dst)=binary.BigEndian.Uint64(t)
            pos+=8
        case defs.T_i16:
            if len(t)<2{return 0}
            *(*uint16)(dst)=binary.BigEndian.Uint16(t)
            pos+=2
        case defs.T_i8:
            *(*uint8)(dst)=t[0]
            pos++
        case defs.T_enum:
            if len(t)<4{return 0}
            *(*int64)(dst)=int64(int32(binary.BigEndian.Uint32(t)))
            pos+=4
        case defs.T_i32:
            if len(t)<4{return 0}
            if f.ptr {
                s.ensure(4,4)
                w:=unsafe.Pointer(&s.buf[s.pos]);s.pos+=4
                *(*unsafe.Pointer)(dst)=w
                dst=w
            }
            *(*uint32)(dst)=binary.BigEndian.Uint32(t)
            pos+=4
        case defs.T_string:
            if len(t)<4{return 0}
            n:=int(binary.BigEndian.Uint32(t))
            if n>len(t)-4 || n>defaultSlabSize/2 {return 0}
            if f.ptr {
                w:=s.allocStrSlot()
                *(*unsafe.Pointer)(dst)=w
                dst=w
            }
            *(*string)(dst)=s.allocString(t[4:4+n])
            pos+=n+4
        case defs.T_list:
            if len(t)<5 || t[0]!=byte(defs.T_string) || binary.BigEndian.Uint32(t[1:])!=3 {return 0}
            a:=lists.alloc(3)
            used:=tryShortList(t[5:],a,s)
            if used==0 {return 0}
            *(*[]string)(dst)=a
            pos+=5+used
        case defs.T_map:
            m,n:=tryTwoStrings(t,s,nil,0)
            if n==0 {return 0}
            *(*map[string]string)(dst)=m
            pos+=n
        }
    }
    if pos==len(b)||b[pos]!=0{return 0}
    return pos+1
}

// The owning decoder starts with zero rows and only inlines rows without an
// InitDefault call. On any miss restart the same row on the ordinary JIT path.
func (sd *sliceAllocDesc) fillRows(b []byte,ptrs []unsafe.Pointer,s *noscanSlab,lists *stringListBlock)(rows,bytes int){
    const blockSize=BLOCK
    for rows<len(ptrs){
        count:=len(ptrs)-rows
        if count>blockSize{count=blockSize}
        ptr:=sd.backing.alloc(count)
        for i:=0;i<count;i++{
            out:=unsafe.Add(ptr,uintptr(i)*sd.elemSize)
            n:=readRow(sd.rows,b[bytes:],out,s,lists)
            if n==0{
                reflect.NewAt(sd.backing.elem,out).Elem().SetZero()
                left:=count-i
                if left!=len(ptrs)-rows {out=sd.backing.alloc(len(ptrs)-rows)}
                for j:=range ptrs[rows:] {ptrs[rows+j]=unsafe.Add(out,uintptr(j)*sd.elemSize)}
                return
            }
            ptrs[rows]=out
            rows++
            bytes+=n
        }
    }
    return
}
