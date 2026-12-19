"""Experiments on map<int32,list<*struct>>. Only one backing per map key."""
from create import *
import json
def prepare_binding(name,mode):
    if (d/name).exists():raise RuntimeError(name)
    shutil.copytree(d/'native',d/name)
    p=d/name/'internal/jit/codec'
    i=p/'ir.go'
    f=p/'dec_runtime.go'
    s=f.read_text()
    a=s.index('row, pos, err = readPtrStructSlice(md, prog, nil, 0')
    b=s.index('\n',a)
    default=s[a:b]
    scanner="""
    if count<=4 && stash==nil && prog.leaf.pc!=0 && !prog.leaf.binary && prog.vt.Size()>0 && prog.vt.Size()<=128 {
        if rows, n:=inlineChildren(md,prog,buf[pos+5:],count,slab);n!=0 {
            pos+=5+n
            row=rows
            break
        }
    }
    """
    alloc="""
    t:=&md.vBacking.bind[n-1]
    rt:=t.Load()
    if rt==nil {
        a:=reflect.StructOf([]reflect.StructField{
            {Name:"Ptrs",Type:reflect.ArrayOf(n,reflect.TypeOf(unsafe.Pointer(nil)))},
            {Name:"Items",Type:reflect.ArrayOf(n,prog.vt)},
        })
        rt=&a
        t.Store(rt)
    }
    group:=reflect.New(*rt).UnsafePointer()
    ptrs:=unsafe.Slice((*unsafe.Pointer)(group),n)
    base:=unsafe.Add(group,uintptr(n)*unsafe.Sizeof(group))
    """
    separate="""
    var ptrs []unsafe.Pointer
    switch n {
        case 1:ptrs=make([]unsafe.Pointer,1)
        case 2:ptrs=make([]unsafe.Pointer,2)
        case 3:ptrs=make([]unsafe.Pointer,3)
        case 4:ptrs=make([]unsafe.Pointer,4)
    }
    base:=md.vBacking.alloc(n)
    """
    if mode in ('bind','small'):
        i.write_text(i.read_text().replace('arr      [9]atomic.Pointer[reflect.Type]', 'arr      [9]atomic.Pointer[reflect.Type]\n bind [4]atomic.Pointer[reflect.Type]'))
    else:
        alloc=separate
    if mode=='bind':
        s=s.replace('''var ptrs []unsafe.Pointer
	if stash != nil {''','''var ptrs []unsafe.Pointer
	if stash != nil {''')
        scanner=scanner.replace('prog.leaf.pc!=0 && !prog.leaf.binary && ','')
        body="""
    pos:=0
    for j:=range ptrs {
        dst:=unsafe.Add(base,uintptr(j)*prog.vt.Size())
        used,err:=runDecode(prog,buf[pos:],dst,slab,child,depth+1,nil)
        if err!=nil{return nil,pos+used,err}
        pos+=used
        ptrs[j]=dst
    }
    return ptrs,pos,nil
    """
        scanner=scanner[:scanner.index('if rows')]+"""
            var used int
            row,used,err=inlineChildren(md,prog,buf[pos+5:],count,slab,child,depth)
            pos+=5+used
            break
        }
        """
        sig='slab *noscanSlab, child *decCtxBuf,depth int)([]unsafe.Pointer,int,error)'
    else:
        sig='slab *noscanSlab)([]unsafe.Pointer,int)'
        body="""
        pos:=0
        start:=slab.pos
        for j:=range ptrs {
            dst:=unsafe.Add(base,uintptr(j)*prog.vt.Size())
            l:=&prog.leaf
            if len(buf)-pos<l.minSize || l.lenOff!=0 && (binary.BigEndian.Uint32(buf[pos+l.lenOff:])>128 || len(slab.buf)-slab.pos<128) {
                slab.pos=start
                return nil,0
            }
            used:=l.try(buf[pos:],dst,slab)
            if used==0 {slab.pos=start;return nil,0}
            pos+=used
            ptrs[j]=dst
        }
        return ptrs,pos
        """
    s=s[:a]+scanner+default+s[b:]
    s+='\nfunc inlineChildren(md *mapDesc, prog *decProg,buf []byte,n int,'+sig+'{\n'+alloc+body+'\n}\n'
    f.write_text(s)
    subprocess.run(['gofmt','-w',i,f],check=True)
    build(name)
if __name__=='__main__':
    for pair in sys.argv[1:]:
        prepare_binding(*pair.split(':'))
