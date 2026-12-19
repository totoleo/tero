"""Prevent a new path from retaining the capacity of formerly large string maps."""
from create import *
def patch(root,cycle):
    f=root/'internal/jit/codec/dec_reuse_rows.go'
    s=f.read_text()
    a=s.index('tables := unsafe.Slice(')
    b=s.index('clearSlice(tables)',a)
    check='&& s.gen%64!=0' if cycle else ''
    s=s[:a]+'''tables:=unsafe.Slice((*map[string]string)(data),n)
    if depth+1<maxHarvestDepth '''+check+'''{
        for i,m:=range tables{
            if s.totalMaps>=maxStashMaps{break}
            // A cleared Go map can retain all its old buckets.
            if len(m)<=64{harvestMap(r.table,*(*unsafe.Pointer)(unsafe.Pointer(&tables[i])),s,depth+1)}
        }
    }
    '''+s[b:]
    f.write_text(s)
    subprocess.run(['gofmt','-w',f],check=True)

if __name__=='__main__':
    for v,cycle in [('capRows',False),('cycleRows',True)]:
        root=d/v
        shutil.copytree(d/'curvePrefix',root)
        patch(root,cycle)
        build(v)
