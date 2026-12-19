// Each entry is a disjoint half-open range, valid only during the
// harvest. The root and the typed stash keep the actual storage alive.
type reuseRange struct{ lo,hi uintptr }

func (s *reuseStash) reserve(data unsafe.Pointer,n int,width uintptr)bool {
    hi,ok:=sliceByteEnd(data,n,width)
    if !ok{return false}
    lo:=uintptr(data)
    a:=s.ranges
    // Find the first range that starts at or beyond lo.
    i,j:=0,len(a)
    for i<j {
        m:=i+(j-i)/2
        if a[m].lo<lo {i=m+1}else{j=m}
    }
    if i>0 && lo<a[i-1].hi || i<len(a) && hi>a[i].lo {return false}
    // Contiguous rows and consecutive slices can share a single entry.
    if i>0 && a[i-1].hi==lo {
        a[i-1].hi=hi
        if i<len(a) && a[i].lo==hi {
            a[i-1].hi=a[i].hi
            copy(a[i:],a[i+1:])
            s.ranges=a[:len(a)-1]
        }
        return true
    }
    if i<len(a) && a[i].lo==hi {a[i].lo=lo;return true}
    a=append(a,reuseRange{})
    copy(a[i+1:],a[i:])
    a[i]=reuseRange{lo,hi}
    s.ranges=a
    return true
}
