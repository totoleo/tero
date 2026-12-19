from ranges import *
def variant(v):
    p=ranges(v,'guard')
    r=p/'dec_reuse.go'
    s=r.read_text()
    if 'fast' in v:
        s=s.replace('type reusePlan struct {','type reusePlan struct {\n checkStructs bool')
        s=s.replace('type reuseStash struct {','type reuseStash struct {\n checkStructs bool')
        s=s.replace('func getReusePlan(','''// A pointer can start inside another reusable object only if the
// containing type has an inline aggregate or the list stores values.
// Visit each reachable type once, including ignored array fields.
func mayHaveInteriorPointers(t reflect.Type,seen map[reflect.Type]bool) bool {
    if seen[t]{return false}
    seen[t]=true
    switch t.Kind() {
    case reflect.Array:
        return true
    case reflect.Struct:
        for i:=0;i<t.NumField();i++{
            f:=t.Field(i).Type
            if f.Kind()==reflect.Struct || mayHaveInteriorPointers(f,seen){return true}
        }
    case reflect.Map:
        return mayHaveInteriorPointers(t.Key(),seen) || mayHaveInteriorPointers(t.Elem(),seen)
    case reflect.Slice:
        return t.Elem().Kind()==reflect.Struct || mayHaveInteriorPointers(t.Elem(),seen)
    case reflect.Pointer:
        return mayHaveInteriorPointers(t.Elem(),seen)
    }
    return false
}

func getReusePlan(''')
        s=s.replace('rtKey:    rtypeKey(vt),','rtKey:    rtypeKey(vt),\ncheckStructs:mayHaveInteriorPointers(vt,make(map[reflect.Type]bool)),')
        assert 'checkStructs:mayHave' in s
        s=s.replace('if stash.reserve(root, 1, plan.size) {','stash.checkStructs=plan.checkStructs\n if !stash.checkStructs||stash.reserve(root, 1, plan.size) {')
        s=s.replace('|| !stash.reserve(ptr, 1, plan.size)', '|| (stash.checkStructs && !stash.reserve(ptr, 1, plan.size))')
    if 'solo' in v:
        s=s.replace('!stash.markSeen(ptr) || !stash.reserve(ptr, 1, plan.size)','stash.totalStructs>=maxStashStructs || !stash.reserve(ptr, 1, plan.size)')
        s=s.replace('!stash.markSeen(data) || !stash.reserve(data, c, unsafe.Sizeof(""))','!stash.reserve(data, c, unsafe.Sizeof(""))')
        s=s.replace(' || !stash.markSeen(hdr.data)','')
        s=s.replace('keepSlice := stash.totalSlices < maxStashSlices && stash.reserve(hdr.data, hdr.cap, f.elemSize)','''if stash.totalSlices>=maxStashSlices || !stash.reserve(hdr.data,hdr.cap,f.elemSize){continue}
        keepSlice := true''')
        s=s.replace('func (s *reuseStash) reserve(data unsafe.Pointer, n int, width uintptr) bool {','func (s *reuseStash) reserve(data unsafe.Pointer, n int, width uintptr) bool {\nif len(s.ranges)>=seenTableSize{return false}')
    if 'lazy' in v:
        # Lazily initialize the filter on the first collision-prone list.
        s=s.replace('s.bits = [64]uint64{}','')
        a=s.index('if s.collides(start, end) {')
        s=s[:a]+'''count:=len(s.ranges)
        conflict:=true
        if count>=12 {
            if count==12{
                s.bits=[64]uint64{}
                for _,x:=range s.ranges{s.collides(x.lo,x.hi)}
            }
            conflict=s.collides(start,end)
        }
        if conflict {'''+s[a+len('if s.collides(start, end) {'):]
    if 'fast' in v or 'solo' in v:
        s=s.replace('var conflict bool','var conflict bool')
    s=s.replace('s.ranges = s.ranges[:0]\n\ts.bits = [64]uint64{}','if len(s.ranges)>0{s.ranges=s.ranges[:0];s.bits=[64]uint64{}}')
    r.write_text(s)
    subprocess.run(['gofmt','-w',r],check=True)
    return p

if __name__=='__main__':
    for v in sys.argv[1:]:
        p=variant(v)
        subprocess.run(['go','test','-mod=readonly','-run','^TestReuse(PointerTo|NestedSliceOverlap)','./internal/jit/codec'],cwd=d/v,check=True)
        build(v)
