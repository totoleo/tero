from create import *
import isolate_child
def prepare(v):
    p=d/v/'internal/jit/codec'
    if (d/v).exists():raise ValueError(v)
    shutil.copytree(d/'child',d/v)
    f=p/'dec_runtime.go'
    s=f.read_text()
    marker='type decProg struct {'
    s=s.replace(marker,marker+'\ncanMoveLeaf bool // scalar fields and at most one owned payload, no initializer')
    init='return &decProg{'
    assert s.count(init)==1
    s=s.replace(init,init+'\ncanMoveLeaf: len(ir.leafFields)>0 && ir.topInit==nil && elemType.Kind()==reflect.Struct && elemType.Size()<=256,')
    begin=s.index('if p.leaf.pc == 0',s.index('func (p *decProg) isolateLargeChild'))
    end=s.index('\n}',begin)
    s=s[:begin]+"""if !p.canMoveLeaf {return ptr}
    slot:=reflect.NewAt(p.vt,ptr).Elem()
    for j:=0;j<slot.NumField();j++ {
        field:=slot.Field(j)
        if (field.Kind()==reflect.String || field.Kind()==reflect.Slice) && field.Len()>defaultSlabSize/2 {
            own:=reflect.New(p.vt)
            own.Elem().Set(slot)
            slot.SetZero()
            return own.UnsafePointer()
        }
    }
    return ptr"""+s[end:]
    s=s.replace('Only scalar leaves','Only small structs').replace('or nested objects that could retain an address in the original value.','or nested objects that could retain an address in the original value.\n// Use the IR eligibility check on both architectures, even where there is\n// no dedicated native leaf entry point. Only inspect large wire frames.')
    f.write_text(s)
    target=p/'large_child_test.go'
    header=(p/'short_strings_test.go').read_text().split('package codec')[0]
    target.write_text(header+(e/'cases/large_child.go').read_text())
    subprocess.run(['gofmt','-w',f,target],check=True)
    build(v)
if __name__=='__main__':
    for v in sys.argv[1:]:prepare(v)

