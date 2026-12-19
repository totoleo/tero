type reuseRange struct{lo,hi uintptr}

func (s *reuseStash) reserve(data unsafe.Pointer,n int,width uintptr)bool{
    end,ok:=sliceByteEnd(data,n,width)
    if !ok{return false}
    start:=uintptr(data)
    if s.collides(start,end){
        for _,other:=range s.ranges{
            if start<other.hi && other.lo<end{return false}
        }
    }
    s.ranges=append(s.ranges,reuseRange{start,end})
    return true
}

// A collision is only a reason to check the exact ranges. Never assume
// that disjoint memory has distinct bits.
func (s *reuseStash) collides(start,end uintptr)bool{
    first,last:=start>>3,(end-1)>>3
    conflict:=false
    if last-first>=64*len(s.bits) {
        for i:=range s.bits{s.bits[i]=^uint64(0)}
        return true
    }
    for first<=last{
        i:=((first>>6)^(first>>14))&(uintptr(len(s.bits))-1)
        mask:=^uint64(0)<<(first&63)
        if first>>6==last>>6 {mask&=^uint64(0)>>(63-(last&63))}
        if s.bits[i]&mask!=0{conflict=true}
        s.bits[i]|=mask
        first=(first|63)+1
    }
    return conflict
}
