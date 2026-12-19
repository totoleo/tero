"""Bound the lifetime of small views and avoid phase lock under decoder sharing."""
from create import *
def guard(name,cyclic=False,prime=True):
    root=d/name
    if not root.exists():shutil.copytree(d/'delivery',root)
    folder='internal/jit/codec'
    def patch(filename,fn):
        f=Path(folder)/filename
        x=fn((d/'delivery'/f).read_text())
        (root/f).write_text(x)
        subprocess.run(['gofmt','-w',root/f],check=True)
    def base(s):
        s=s.replace('leafRows          bool','leafRows          bool\nrenew uint8',1)
        a=s.index('\n}',s.index('func (s *reuseStash) nextGen()'))
        return s[:a]+"""
        phase:=s.gen%rowMapRenewalPeriod
        s.renew=0
        if phase%rowMapRenewalStep==0 {s.renew=uint8(phase/rowMapRenewalStep)}
"""+s[a:]
    def rows(s):
        s=s.replace('rowMapRenewalPeriod = 64','rowMapRenewalPeriod = 67')
        s=s.replace('s.totalSlices >= maxStashSlices ||','s.totalSlices >= maxStashSlices || len(s.ranges)>=maxStashSlices ||')
        s=s.replace('s.pushSlice(r.key, data, n)','if !s.renewStorage(data){s.pushSlice(r.key,data,n)}')
        a=s.index('// Replace one cohort')
        b=s.index('harvestMap(r.table, raw',a)
        s=s[:a]+'''if s.renewStorage(raw){continue}
            '''+s[b:]
        s+="""
// A period coprime with ordinary round-robin widths ensures a decoder
// reused for 2, 8 or 64 targets does not always miss the same ones.
func (s *reuseStash) renewStorage(p unsafe.Pointer) bool {
    if s.renew==0{return false}
    x:=uintptr(p)
    return uint8((x>>4)^(x>>13))&7+1==s.renew
}
"""
        if cyclic:
            s=s.replace("if !s.renewStorage(data){","if s.gen%rowMapRenewalPeriod!=0{")
        if not prime:
            s=s.replace("rowMapRenewalPeriod = 67","rowMapRenewalPeriod = 131").replace("rowMapRenewalStep   = 8","rowMapRenewalStep   = 16")
        return s
    def leaf(s):
        return s.replace('if !s.markSeen(data) ||','if s.renewStorage(data) || !s.markSeen(data) ||')
    patch('dec_reuse.go',base)
    patch('dec_reuse_rows.go',rows)
    patch('dec_reuse_leaf_rows.go',leaf)
    for pat in ['renew uint8','s.renewStorage','s.renew']:
        assert pat.replace(" ","") in "".join((root/folder/('dec_reuse.go' if pat=='renew uint8' else 'dec_reuse_rows.go')).read_text().split())
if __name__=='__main__':
    guard('primeGuard')
    guard('pulseGuard',cyclic=True)
    guard('longGuard',prime=False)
