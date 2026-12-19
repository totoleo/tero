"""Compare per-root expiry against a global golden-ratio sequence."""
from create import *
source=d/'delivery/internal/jit/codec'

def implement(root,mode):
    path=root/'internal/jit/codec'
    f=path/'dec_reuse.go'
    s=(source/f.name).read_text()
    s=s.replace('leafRows          bool','leafRows          bool\nrenewGroup uint8',1)
    if mode in ('root','pulse'):
        s=s.replace('type seenEntry struct {','type seenEntry struct {\n')
        s=s.replace('gen uint32\n}', 'gen uint32\nrowPhase uint8\n}',1)
        s=s.replace('func (s *reuseStash) markSeen(p unsafe.Pointer) bool {','''
// The root is always the first address claimed in a generation. Keep
// its replacement phase in the existing seen slot, so round-robin
// destinations cannot miss a global schedule. The old address is
// compared as an integer only. It never grants permission to reuse.
func (s *reuseStash) markRoot(p unsafe.Pointer) {
    u:=uintptr(p)
    h:=(u>>4)^(u>>13)
    e:=&s.seen[h&(seenTableSize-1)]
    phase:=uint8(1)
    s.renewGroup=0
    switch {
    case e.gen==0:
        // First visit to this slot.
    case e.ptr==u && e.rowPhase!=0:
        phase=e.rowPhase%rowMapRenewalPeriod+1
        if phase%rowMapRenewalStep==0 {
            s.renewGroup=phase/rowMapRenewalStep
        }
    default:
        // Lost history. Replace the new row storage on a collision.
        s.renewGroup=renewEveryGroup
    }
    *e=seenEntry{ptr:u,gen:s.gen,rowPhase:phase}
}

func (s *reuseStash) markSeen(p unsafe.Pointer) bool {''')
        s=s.replace('e.ptr = u\n\t\t\te.gen = g','*e=seenEntry{ptr:u,gen:g}')
        assert 'e.gen = g' not in s
        s=s.replace('stash.markSeen(root)','stash.markRoot(root)')
    elif mode=='global':
        a=s.index('\n}',s.index('func (s *reuseStash) nextGen()'))
        s=s[:a]+'''
        phase:=(s.gen*0x9e3779b9)>>26
        s.renewGroup=0
        if phase<8{s.renewGroup=uint8(phase)+1}
'''+s[a:]
    else:raise ValueError(mode)
    f.write_text(s)
    rows=path/'dec_reuse_rows.go'
    s=(source/rows.name).read_text()
    a=s.index('// Periodically stop lending')
    b=s.index('// A []*T field',a)
    s=s[:a]+'''// Neither a Go map's length nor a slice's capacity reveals the size
// of a hidden backing allocation. Renew a fraction of row storage on
// each scheduled visit without keeping the original objects alive.
const (
    rowMapRenewalPeriod=64
    rowMapRenewalStep=8
    renewalGroups=rowMapRenewalPeriod/rowMapRenewalStep
    renewEveryGroup=renewalGroups+1
)

func (s *reuseStash) renewStorage(p unsafe.Pointer) bool {
    if s.renewGroup==0{return false}
    u:=uintptr(p)
    group:=uint8(((u>>4)^(u>>13))%renewalGroups)+1
    return s.renewGroup==renewEveryGroup || s.renewGroup==group
}

'''+s[b:]
    s=s.replace('s.totalSlices >= maxStashSlices ||','len(s.ranges)>=maxStashSlices || s.totalSlices >= maxStashSlices ||')
    s=s.replace('s.pushSlice(r.key, data, n)','''// Still visit the children of a retired slice. Their lifetime is
    // independent. The range bound above also counts retired slices.
    if !s.renewStorage(data){s.pushSlice(r.key,data,n)}''')
    a=s.index('// Replace one cohort')
    b=s.index('harvestMap(r.table, raw',a)
    s=s[:a]+'''if s.renewStorage(raw){continue}
            '''+s[b:]
    if mode=='pulse':
        s=s.replace('if !s.renewStorage(data){s.pushSlice(r.key,data,n)}',
                    'if s.renewGroup<renewalGroups{s.pushSlice(r.key,data,n)}')
    rows.write_text(s)
    leaf=path/'dec_reuse_leaf_rows.go'
    s=(source/leaf.name).read_text().replace('if !s.markSeen(data) ||','''// A retained row also owns its child pointers, which may point
            // inside unrelated large arrays supplied by the caller.
            if s.renewStorage(data) || !s.markSeen(data) ||''')
    leaf.write_text(s)
    subprocess.run(['gofmt','-w',f,leaf,rows],check=True)

if __name__=='__main__':
    for v,mode in [('rootGuard','root'),('rowPulse','pulse'),('epochGuard','global')]:
        if not (d/v).exists():shutil.copytree(d/'delivery',d/v)
        implement(d/v,mode)
