// shortStringEnds validates three length-prefixed strings without changing
// the destination or allocation cursor. Offsets exclude all length words.
// The caller reserves room for the exact number of words in the run and
// bounds payloads by half a slab. This also rejects negative wire lengths.
func shortStringEnds(src []byte,limit int)(int,int,int){
    a:=int(binary.BigEndian.Uint32(src))
    if a==0 || a>limit {return 0,0,0}
    b:=a+int(binary.BigEndian.Uint32(src[4+a:]))
    if b==a || b>limit {return 0,0,0}
    c:=b+int(binary.BigEndian.Uint32(src[8+b:]))
    if c==b || c>limit {return 0,0,0}
    return a,b,c
}

// Finish a three-string list in the allocation exit, without adding the
// backing array to the VM roots or queuing a pointer write per string.
func tryStringTriple(src []byte,dst []string,s *noscanSlab)int{
    const words=3*4
    if len(src)<words{return 0}
    limit:=len(src)-words
    if limit>defaultSlabSize/2{limit=defaultSlabSize/2}
    a,b,c:=shortStringEnds(src,limit)
    if c==0 || c>len(s.buf)-s.pos{return 0}
    out:=s.buf[s.pos:s.pos+c]
    s.pos+=c
    copy(out[:a],src[4:4+a])
    copy(out[a:b],src[8+a:8+b])
    copy(out[b:],src[12+b:12+c])
    text:=unsafe.String(unsafe.SliceData(out),c)
    dst[0],dst[1],dst[2]=text[:a],text[a:b],text[b:]
    return words+c
}

// Check both entries before consuming any slab space or popping a map.
// Leave every miss to decodeMap for the original error and partial result.
func tryStringMapPair(src []byte,s *noscanSlab,stash *reuseStash,key uintptr)(map[string]string,int){
    const header=6
    const overhead=header+4*4
    if len(src)<overhead || src[0]!=byte(defs.T_string) || src[1]!=byte(defs.T_string) || binary.BigEndian.Uint32(src[2:])!=2{return nil,0}
    payload:=src[header:]
    limit:=len(src)-overhead
    if limit>defaultSlabSize/2 {limit=defaultSlabSize/2}
    a,b,c:=shortStringEnds(payload,limit)
    if c==0{return nil,0}
    n:=c+int(binary.BigEndian.Uint32(payload[12+c:]))
    if n==c || n>limit || n>len(s.buf)-s.pos{return nil,0}
    out:=s.buf[s.pos:s.pos+n]
    s.pos+=n
    copy(out[:a],payload[4:4+a])
    copy(out[a:b],payload[8+a:8+b])
    copy(out[b:c],payload[12+b:12+c])
    copy(out[c:],payload[16+c:16+n])
    text:=unsafe.String(unsafe.SliceData(out),n)
    m:=reuseOrMakeMap[string,string](stash,key,2)
    // Insert in wire order so the last value wins for duplicate keys.
    m[text[:a]]=text[a:b]
    m[text[b:c]]=text[c:]
    return m,overhead+n
}
