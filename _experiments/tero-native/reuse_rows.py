from candidates import *
def rows(v):
    p=candidate(v,'vanilla')
    decl=(d/'row4/internal/jit/codec/eager_rows.go').read_text()
    decl=decl[:decl.index('// The owning decoder starts')]
    decl=decl.replace("lists *stringListBlock","stash *reuseStash")
    decl=decl.replace('a := lists.alloc(3)','''var a []string
    if ptr,c:=stash.popSlice(stringElemKey,3);ptr!=nil {
        a=unsafe.Slice((*string)(ptr),c)[:3]
    }else{a=make([]string,3)}''')
    decl=decl.replace('rowtryShortList','tryShortList').replace('rowtryTwoStrings(t, s, nil, 0)','tryTwoStrings(t,s,stash,rtypeKey(reflect.TypeOf(map[string]string{})))')
    assert 'rowtry' not in decl
    decl=decl.replace('fs, err := defs.ResolveFields(t)','if t.Kind()!=reflect.Struct{return nil};fs, err := defs.ResolveFields(t)')
    file=p/'reuse_rows.go'
    file.write_text(decl)
    f=p/'dec_runtime.go'
    s=f.read_text()
    s=s.replace('type decProg struct {','type decProg struct {\n rows []rowField')
    s=s.replace('return &decProg{\n\t\tcanStop:', 'return &decProg{\n rows:planRows(elemType),\ncanStop:')
    marker='ctx := &cur.ctx'
    assert s.count(marker)==1
    s=s.replace(marker,'''if stash!=nil && depth>0 && prog.rows!=nil {
        if used:=readRow(prog.rows,buf,root,slab,stash);used>0{return used,nil}
    }
    '''+marker)
    f.write_text(s)
    subprocess.run(['gofmt','-w',f,file],check=True)
if __name__=='__main__':
    for v in sys.argv[1:]:
        rows(v)
        build(v)
