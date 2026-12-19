"""Use short-lived address membership as a reuse hint for new nested string tables."""
from create import *
layout='''
// The table is used only to exclude storage the caller may have
// substituted since the last call. An address is never dereferenced.
// No identity check replaces the alias or length checks.
type rowIDs [2*maxStashMaps]uintptr

func (ids *rowIDs) match(p unsafe.Pointer, remember bool) bool{
    v:=uintptr(p)
    if v==0{return false}
    h:=v>>4 ^ v>>13 ^ v>>23
    for i:=uintptr(0);i<8;i++{
        e:=&ids[(h+i)&(uintptr(len(ids))-1)]
        if *e==v{return true}
        if *e==0{
            if remember{*e=v}
            return false
        }
    }
    return false
}
func (s *reuseStash) rememberRows(items []unsafe.Pointer) {
    if s.rowIDs==nil{s.rowIDs=new(rowIDs)}
    for _,v:=range items{
        if s.rowSeen>=maxStashMaps{break}
        s.rowIDs.match(v,true)
        s.rowSeen++
    }
}
func (s *reuseStash) decodedTable(p unsafe.Pointer) bool{
    return s.rowIDs!=nil && s.rowIDs.match(p,false)
}
'''
def patch(root,how):
    c=root/'internal/jit/codec'
    f=c/'dec_reuse.go'
    s=f.read_text()
    s=s.replace('type reuseStash struct {','type reuseStash struct {\n trackRows bool\n rowIDs *rowIDs\n rowSeen int')
    s=s.replace('type reusePlan struct {','type reusePlan struct {\n trackRows bool')
    marker='plan.hasContainers = len(plan.fields) > 0'
    s=s.replace(marker,marker+'''
        if !plan.skipRows {
            for i:=range plan.fields{
                f:=&plan.fields[i]
                if f.row!=nil || (f.mapInfo!=nil && f.mapInfo.row!=nil) {plan.trackRows=true; break}
            }
        }''')
    marker='harvestAndZeroRoot(plan, data, stash)'
    s=s.replace(marker,'''stash.trackRows=plan.trackRows
        '''+marker+'''
        if stash.rowIDs!=nil && stash.rowSeen!=0 {
            clearSlice(stash.rowIDs[:])
            stash.rowSeen=0
        }''')
    s=s.replace('s.ranges = nil','s.ranges = nil\n s.rowIDs=nil\n s.rowSeen=0')
    f.write_text(s)
    x=c/'dec_reuse_rows.go'
    s=x.read_text()
    m='if len(m) <= 64 {'
    assert s.count(m)==1
    s=s.replace(m,'''raw:=*(*unsafe.Pointer)(unsafe.Pointer(&tables[i]))
        if len(m)<=64 && s.decodedTable(raw) {''')
    s=s.replace('harvestMap(r.table, *(*unsafe.Pointer)(unsafe.Pointer(&tables[i])), s, depth+1)','harvestMap(r.table,raw,s,depth+1)')
    code=layout
    if how=='small':
        code=code.replace('2*maxStashMaps','maxStashMaps/2')
    if how=='period':
        code=code.replace('return s.rowIDs!=nil &&','return s.gen%64!=0 && s.rowIDs!=nil &&')
    x.write_text(s+code)
    y=c/'dec_runtime.go'
    s=y.read_text()
    z=s.index('return pos, nil',s.index('func decodeMapList('))
    s=s[:z]+'''if stash!=nil && stash.trackRows && md.fast==mapFastStrStr && len(items)>0 && stash.rowSeen<maxStashMaps {
        stash.rememberRows(items)
    }
    '''+s[z:]
    y.write_text(s)
    subprocess.run(['gofmt','-w',f,x,y],check=True)

if __name__=='__main__':
    for v,how in [('trackRows','normal'),('littleRows','small'),('periodRows','period')]:
        shutil.copytree(d/'capRows',d/v)
        patch(d/v,how)
        build(v)

