"""Reuse the existing bounded storage during eager decoding of nested rows."""
from create import *
def make(name,mode):
    shutil.copytree(d/'native',d/name)
    f=d/name/'internal/jit/codec/dec_reuse.go'
    s=f.read_text()
    s=s.replace('reuseMapStrPtr\n)', '''reuseMapStrPtr
    reuseMapI32Rows
    reuseMapI64Rows
    reuseMapStrRows
)''',1)
    assert 'reuseMapStrRows' in s
    for t in ('reuseField','reuseMapInfo'):
        m='type '+t+' struct {'
        s=s.replace(m,m+'\n row *reuseRow')
    marker='k := ft.Key()\n\tv := ft.Elem()'
    assert s.count(marker)==1
    s=s.replace(marker,marker+'''
    if mi.kind==reuseMapI32Rows || mi.kind==reuseMapI64Rows || mi.kind==reuseMapStrRows {
        mi.row=buildRowLocked(v,0)
        if mi.row==nil {mi.kind=reuseMapGeneric}
    }''',1)
    marker='switch {\n\tcase kIsStr && vIsStr:'
    assert s.count(marker)==1
    s=s.replace(marker,'''rowStruct:=vIsSlice && v.Elem().Kind()==reflect.Pointer && v.Elem().Elem().Kind()==reflect.Struct
    switch {
    case kIsI32 && (rowStruct||v==reflect.TypeOf([]map[string]string(nil))):
        return reuseMapI32Rows
    case kIsI64Pure && rowStruct:
        return reuseMapI64Rows
    case kIsStr && rowStruct:
        return reuseMapStrRows
    case kIsStr && vIsStr:''')
    m='switch mi.kind {\n\tcase reuseMapStrListStr:'
    assert s.count(m)==1
    s=s.replace(m,'''switch mi.kind {
    case reuseMapI32Rows:
        harvestRowMap[int32](mi.row,raw,stash,depth,keepMap)
    case reuseMapI64Rows:
        harvestRowMap[int64](mi.row,raw,stash,depth,keepMap)
    case reuseMapStrRows:
        harvestRowMap[string](mi.row,raw,stash,depth,keepMap)
    case reuseMapStrListStr:''')
    if mode!='onlyrows':
        marker='rf.sliceKind = reuseSliceBinary'
        assert s.count(marker)==1
        s=s.replace(marker,marker+'''
            case elem.Kind()==reflect.Slice:
                rf.row=buildRowLocked(ft,0)''')
    marker='hdr := (*sliceHeader)(fieldPtr)'
    assert s.count(marker)==1
    s=s.replace(marker,marker+'''
            if f.row!=nil{
                f.row.harvest(stash,hdr.data,hdr.len,hdr.cap,depth)
                continue
            }''')
    action={'maps':'return nil','slices':'// Strip pointers without reusing their targets.','all':'r.object=buildReusePlanLocked(elem.Elem())','onlyrows':'r.object=buildReusePlanLocked(elem.Elem())'}[mode]
    s+='\n'+(e/'cases/recycle.go.txt').read_text().replace('POINTER',action)
    f.write_text(s)
    subprocess.run(['gofmt','-w',f],check=True)
if __name__=='__main__':
    for arg in sys.argv[1:]:
        name,mode=arg.split(':')
        make(name,mode)
        build(name)

