from create import *
from combine import combo

def variant(name):
    p=combo(name,'trio','base')
    f=p/'dec_runtime.go'
    s=f.read_text()
    def cut(s,startname):
        a=s.index('func '+startname+'(')
        b=s.index('\n}',a)+2
        return s[:a]+s[b:]
    if name.startswith('block'):
        p=combo(name,'trio','base')
        for leaf in ('eager_rows.go','ir.go','dec_runtime.go'):
            shutil.copyfile(d/'row4/internal/jit/codec'/leaf,p/leaf)
        s=f.read_text().replace('stash == nil && sd.rows != nil','stash == nil && cnt>=16 && sd.rows != nil')
        if name.startswith('block7'):
            leaf=p/'eager_rows.go'
            leaf.write_text(leaf.read_text().replace('const blockSize = 4','const blockSize = 7'))
        f.write_text(s)
    elif name=='vanilla':
        pass
    else:
        s=s[:s.index('// Only consume on a full hit.')]+(e/'cases/packed.go').read_text()
        s=s.replace('tryShortList(','tryShortStrings(').replace('tryTwoStrings(','tryShortMap(').replace('if cnt == 3 {\n\t\t\t\t\t\tv :=', 'if cnt>=2 && cnt<=4 {\n\t\t\t\t\t\tv :=')
        assert 'cnt>=2' in s
        if name.startswith('copy'):
            a=s.index('copy(dst[:i],b[4:4+i])')
            b=s.index('data:=unsafe.String',a)
            s=s[:a]+"""if count==4 && i<=4 && k-j<=4 && j>=4 && n-j>=4 {
                binary.LittleEndian.PutUint32(dst,binary.LittleEndian.Uint32(b[4:]))
                copy(dst[i:j],b[8+i:8+j])
                binary.LittleEndian.PutUint32(dst[j:],binary.LittleEndian.Uint32(b[12+j:]))
                copy(dst[k:],b[16+k:16+n])
            } else if count==3 && i<=4 && j-i<=4 && n-i>=4 {
                binary.LittleEndian.PutUint32(dst,binary.LittleEndian.Uint32(b[4:]))
                binary.LittleEndian.PutUint32(dst[i:],binary.LittleEndian.Uint32(b[8+i:]))
                copy(dst[j:],b[12+j:12+k])
            } else {
            """+s[a:b]+"""}
            """+s[b:]
        if name=='central':
            a=s.index('if md.fast == mapFastStrStr {',s.index('case vm.ExitDecodeMap:'))
            b=s.index('raw, newIC, err := decodeMap(md, buf',a)
            s=s[:a]+s[b:]
            a=s.index('if md.fast == mapFastStrStr {',s.index('func decodeMapList('))
            b=s.index('raw, end, err := decodeMap(md, buf, pos, slab',a)
            s=s[:a]+s[b:]
            a=s.index('func decodeMap(')
            b=s.index('\n',a)
            s=s[:b]+"""
    if md.fast==mapFastStrStr {
        if m,n:=tryShortMap(buf[pos:],slab,stash,md.rtKey);n!=0{return *(*unsafe.Pointer)(unsafe.Pointer(&m)),pos+n,nil}
    }
    return decodeGeneralMap(md,buf,pos,slab,cur,depth,stash)
}

"""+s[a:b].replace('func decodeMap(','func decodeGeneralMap(')+s[b:]
        f.write_text(s)
    subprocess.run(['gofmt','-w',f],check=True)
    return p

if __name__=='__main__':
    for v in sys.argv[1:]:
        variant(v)
        build(v)
