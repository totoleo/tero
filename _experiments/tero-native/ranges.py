from create import *

def ranges(v,mode):
    p=load(v)
    for f in ('dec_reuse.go','reuse_overlap_test.go','string_slot_test.go','dec_runtime.go'):
        if f=='dec_reuse.go':
            code=subprocess.check_output(['git','show','3c91f8e:internal/jit/codec/dec_reuse.go'],cwd=d/'dev',text=True)
            (p/f).write_text(code)
        else:
            shutil.copyfile(d/'dev/internal/jit/codec'/f,p/f)
    r=p/'dec_reuse.go'
    if mode=='prior':return p
    s=r.read_text()
    s=s.replace('end  uintptr\n','')
    s=s.replace('type reuseStash struct {','type reuseStash struct {\nranges []reuseRange')
    s=s.replace('func (s *reuseStash) wipe() {','func (s *reuseStash) wipe() {\ns.ranges=s.ranges[:0]')
    s=s.replace('s.maps = nil','s.ranges=nil\n s.maps = nil',1)
    a=s.index('func (s *reuseStash) overlapsSlice(')
    b=s.index('func (s *reuseStash) pushSlice',a)
    c=s.index('for i := range s.slices',b)
    body=(e/'cases'/('guard.go' if mode=='guard' else 'ranges.go')).read_text()
    s=s[:a]+body+'\nfunc (s *reuseStash) pushSlice(elemRT uintptr,data unsafe.Pointer,c int){\n'+s[c:]
    if mode=='guard':
        s=s.replace("type reuseStash struct {","type reuseStash struct {\n bits [64]uint64")
        s=s.replace('s.ranges=s.ranges[:0]','s.ranges=s.ranges[:0];s.bits=[64]uint64{}')
        s=s.replace('>=64*len(s.bits)','>=64*uintptr(len(s.bits))')
    s=s.replace('data: data, end: end, cap: c','data: data, cap: c')
    s=s.replace('|| stash.overlapsSlice(', '|| !stash.reserve(').replace('&& !stash.overlapsSlice(', '&& stash.reserve(')
    s=s.replace('stash.pushSlice(stringElemKey, data, c, unsafe.Sizeof(""))','stash.pushSlice(stringElemKey,data,c)')
    s=s.replace('stash.pushSlice(f.elemKey, hdr.data, hdr.cap, f.elemSize)','stash.pushSlice(f.elemKey,hdr.data,hdr.cap)')
    s=s.replace('if ptr == nil || !stash.markSeen(ptr) {','if ptr == nil || !stash.markSeen(ptr) || !stash.reserve(ptr,1,plan.size) {')
    s=s.replace('stash.markSeen(root)\n\tharvestFields(plan, root, stash, 0)','''stash.markSeen(root)
    if stash.reserve(root,1,plan.size) {
        harvestFields(plan,root,stash,0)
    }''')
    if mode=='linear':
        a=s.index('a:=s.ranges')
        b=s.index('func (s *reuseStash) pushSlice',a)
        s=s[:a]+"""for _,entry:=range s.ranges{
            if lo<entry.hi && entry.lo<hi{return false}
        }
        s.ranges=append(s.ranges,reuseRange{lo,hi})
        return true
    }
    """+s[b:]
    r.write_text(s)
    subprocess.run(['gofmt','-w',r],check=True)
    return p

if __name__=='__main__':
    for v in sys.argv[1:]:
        p=ranges(v,v)
        if v!='prior':
            subprocess.run(['go','test','-mod=readonly','-run','^TestReuse(PointerTo|NestedSliceOverlap)','./internal/jit/codec'],cwd=d/v,check=True)
        build(v)
