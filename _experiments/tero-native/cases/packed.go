// Read two to four short strings in a single pass over their lengths.
// The wire words stay in the input. Only payload bytes occupy the slab.
// Return zero without changing the cursor if any part needs the slow path.
func (s *noscanSlab) unpackStrings(b []byte, count int) (a,x,c,y string,used int) {
    limit:=len(b)-4*count
    if limit<0{return}
    i:=int(binary.BigEndian.Uint32(b))
    if i>limit{return}
    j:=i+int(binary.BigEndian.Uint32(b[4+i:]))
    if j>limit{return}
    k:=j
    if count>=3 {
        k+=int(binary.BigEndian.Uint32(b[8+j:]))
        if k>limit{return}
    }
    n:=k
    if count==4 {
        n+=int(binary.BigEndian.Uint32(b[12+k:]))
        if n>limit{return}
    }
    if n>defaultSlabSize/2 || n>len(s.buf)-s.pos{return}
    dst:=s.buf[s.pos:s.pos+n]
    s.pos+=n
    copy(dst[:i],b[4:4+i])
    copy(dst[i:j],b[8+i:8+j])
    if count>=3 {copy(dst[j:k],b[12+j:12+k])}
    if count==4 {copy(dst[k:],b[16+k:16+n])}
    data:=unsafe.String(unsafe.SliceData(dst),n)
    return data[:i],data[i:j],data[j:k],data[k:],4*count+n
}

func tryShortMap(b []byte,s *noscanSlab,stash *reuseStash,key uintptr)(map[string]string,int){
    if len(b)<6 || binary.BigEndian.Uint16(b)!=0x0b0b || binary.BigEndian.Uint32(b[2:])!=2{return nil,0}
    a,x,c,y,n:=s.unpackStrings(b[6:],4)
    if n==0{return nil,0}
    m:=reuseOrMakeMap[string,string](stash,key,2)
    m[a]=x
    m[c]=y
    return m,n+6
}

func tryShortStrings(b []byte,dst []string,s *noscanSlab)int{
    a,x,c,y,n:=s.unpackStrings(b,len(dst))
    if n!=0{
        dst[0],dst[1]=a,x
        if len(dst)>=3 {dst[2]=c}
        if len(dst)==4 {dst[3]=y}
    }
    return n
}
