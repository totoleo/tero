"""Test short wire templates separately from reuse of owned, pointer-valued map rows."""
from create import *

def once(s,old,new):
    assert s.count(old)==1,(s.count(old),old)
    return s.replace(old,new)

def patch(folder,template,retain):
    dec=folder/'dec_runtime.go'
    s=dec.read_text()
    enc=folder/'enc_runtime.go'
    files=[dec]
    if template:
        f=folder/'wide_leaf.go'
        code=(e/'cases/wide_leaf.go.txt').read_text()
        a=code.index('var data string')
        b=code.index('n:=len(data)',a)
        code=code[:a]+'''if p.blob{return 0}
        data:=*(*string)(unsafe.Add(src,p.text))
        '''+code[b:]
        code=code.replace('if p.blob{return 0}\n    binary.BigEndian','binary.BigEndian')
        f.write_text(code)
        files+=[f,enc]
        src=once(enc.read_text(),'type encProg struct {','type encProg struct {\n wide *wideLeaf')
        src=once(src,'leafPC:      leafPC,','leafPC:      leafPC,\n wide:wideEncoder(vt,ir,leafPC),')
        a=src.index('func encodeMapStruct(')
        z=src.index('\n',a)
        src=src[:z]+'''
            if prog.wide!=nil && w==nil {
                if n:=prog.wide.write(buf,p);n>0{return n,nil}
            }'''+src[z:]
        enc.write_text(src)
        s=once(s,'type decProg struct {','type decProg struct {\n wide *wideLeaf')
        s=once(s,'leaf:       leaf,','leaf:       leaf,\n wide:widePlan(ir.leafFields),')
        a=s.index('func runDecode(')
        z=s.index('if prog.leaf.pc != 0',a)
        s=s[:z]+'''if prog.wide!=nil {
            if n:=prog.wide.read(buf,root,slab);n>0{return n,nil}
        } else '''+s[z:]
    if retain:
        f=folder/'dec_reuse.go'
        r=f.read_text()
        for typ in ('reuseStash','reusePlan'):
            r=once(r,'type '+typ+' struct {','type '+typ+' struct {\n leafMap bool')
        r=once(r,'plan.hasContainers = len(plan.fields) > 0','plan.hasContainers = len(plan.fields) > 0\n plan.leafMap=asLeafMap(plan)')
        r=once(r,'stash.skipRows = plan.skipRows','''stash.skipRows = plan.skipRows
        stash.leafMap=plan.leafMap
        if plan.leafMap {
            harvestLeafRows(plan,root,stash)
            zeroStruct(plan,root)
            return
        }''')
        r=r+'\n'+(e/'cases/retain_leaf.go.txt').read_text()
        f.write_text(r)
        files+=[f]
        s=once(s,'type decProg struct {','type decProg struct {\n completeLeaf bool')
        s=once(s,'leaf:       leaf,','leaf:       leaf,\n completeLeaf:leaf.pc!=0 && elemType.Kind()==reflect.Struct && len(ir.leafFields)==elemType.NumField(),')
        a=s.index('func readPtrStructSlice(')
        start=s.index('var ptrs []unsafe.Pointer',a)
        end=s.index('if ptrs == nil',start)
        s=s[:start]+'''var ptrs []unsafe.Pointer
        borrowed:=false
        if stash != nil {
            key:=md.vListElemKey
            if stash.leafMap {key=md.rtKey}
            if data,capN:=stash.popSlice(key,cnt);data!=nil{
                ptrs=unsafe.Slice((*unsafe.Pointer)(data),capN)
                borrowed=stash.leafMap
                if borrowed{clearSlice(ptrs[cnt:])}
                ptrs=ptrs[:cnt]
            }
        }
        '''+s[end:]
        a=s.index('var ep unsafe.Pointer',start)
        b=s.index('if ep == nil {',a)
        lookup='if n:=vProg.leaf.try(buf[pos:],ep,slab);n!=0{pos+=n;continue}'
        if template:
            lookup='''if vProg.wide!=nil {
                if n:=vProg.wide.read(buf[pos:],ep,slab);n!=0{pos+=n;continue}
            }else '''+lookup
        s=s[:a]+'''var ep unsafe.Pointer
        if borrowed {
            ep=ptrs[i]
            if ep!=nil {
                if vProg.completeLeaf {
                    '''+lookup+'''
                }
                reflect.NewAt(vProg.vt,ep).Elem().SetZero()
            }
        } else if stash!=nil { ep=stash.popStruct(md.vStructKey) }
        '''+s[b:]
    dec.write_text(s)
    subprocess.run(['gofmt','-w',*files],check=True)

def make(v,template,retain,base='reviewed'):
    dest=d/v
    shutil.copytree(d/base,dest)
    patch(dest/'internal/jit/codec',template,retain)

if __name__=='__main__':
    for name,a,b in [('wideGo',True,False),('leafStorage',False,True),('leafWide',True,True)]:
        make(name,a,b)
        build(name)

