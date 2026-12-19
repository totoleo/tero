"""Split the replacement work across 4, 8 or 16 calls in a 64-call cycle."""
from create import *
def wave(v,every):
    if not (d/v).exists():shutil.copytree(d/'eager',d/v)
    f=d/v/'internal/jit/codec/dec_reuse_rows.go'
    s=(d/'eager'/f.relative_to(d/v)).read_text()
    marker='''// A cleared Go map can retain all its old buckets.
			if len(m) <= maxRowMapEntries {
				harvestMap(r.table, *(*unsafe.Pointer)(unsafe.Pointer(&tables[i])), s, depth+1)
			}'''
    assert s.count(marker)==1
    extra='''if len(m)>maxRowMapEntries { continue }
            raw:=*(*unsafe.Pointer)(unsafe.Pointer(&tables[i]))
            // Spread the cost over several calls. Only sample the map
            // address in the current call. No pointer survives a decode.
            if s.gen % step == 0 {
                x:=uintptr(raw)
                if ((x>>4)^(x>>13)^uintptr(s.gen/step))&(64/step-1)==0 {continue}
            }
            harvestMap(r.table,raw,s,depth+1)'''
    f.write_text(s.replace(marker,extra.replace('step',str(every))))
    subprocess.run(['gofmt','-w',f],check=True)
    build(v)
if __name__=='__main__':
    for every in (4,8,16): wave("wave"+str(every),every)
