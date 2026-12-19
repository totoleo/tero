from create import *

def isolate(s):
    # Keep large generic map dispatch off the string hot paths.
    a=s.index('func measureMapWithPair(')
    s=s[:a]+'''func measureMapWithPair(md *mapDesc, rawMap unsafe.Pointer, pair *stringMapPair) (int,error) {
    if md.fast==mapFastStrStr {
        m:=*(*map[string]string)(unsafe.Pointer(&rawMap))
        if md.inList && pair!=nil && len(m)==2 {
            if keys,x,y:=pair.lookup(m);keys!=nil {
                return 22+len(keys.first)+len(x)+len(keys.second)+len(y),nil
            }
        }
        return measureStringMap(m),nil
    }
    return measureOtherMap(md,rawMap,pair)
}
func measureStringMap(m map[string]string) int {
    sz:=6+8*len(m)
    left:=len(m)
    for k,v:=range m {
        sz+=len(k)+len(v)
        if left--;left==0 {break}
    }
    return sz
}
'''+s[a:].replace('func measureMapWithPair(','func measureOtherMap(',1)
    a=s.index('case mapFastStrStr:',s.index('func measureOtherMap('))
    b=s.index('case mapFastStrI64:',a)
    s=s[:a]+s[b:]
    a=s.index('func encodeMapWithPair(')
    b=s.index('case mapFastStrStr:',a)
    c=s.index('case mapFastStrI64:',b)
    old=s[a:b].replace('func encodeMapWithPair','func encodeOtherMap')
    left=s.index('pos := 6',b)
    s=s[:a]+'''func encodeMapWithPair(md *mapDesc, buf []byte, w thrift.NocopyWriter, rawMap unsafe.Pointer, pair *stringMapPair) (int,error) {
    if md.fast!=mapFastStrStr {return encodeOtherMap(md,buf,w,rawMap,pair)}
    if len(buf)<6{return 0,errNoMem}
    binary.BigEndian.PutUint16(buf,0x0b0b)
    m:=*(*map[string]string)(unsafe.Pointer(&rawMap))
    binary.BigEndian.PutUint32(buf[2:],uint32(len(m)))
    if md.inList && pair!=nil && len(m)==2 {
        if keys,x,y:=pair.lookup(m);keys!=nil {
            pos,err:=writeStringEntry(buf,6,keys.first,x)
            if err!=nil{return pos,err}
            return writeStringEntry(buf,pos,keys.second,y)
        }
    }
    return writeStringMapEntries(buf,m)
}
func writeStringMapEntries(buf []byte,m map[string]string) (int,error) {
'''+s[left:c]+'''}
'''+old+s[c:]
    return s

def split(s):
    start=s.index('func (p *stringMapPair) lookup(')
    begin=s.index('keys = &p.keys[slot]',start)
    first=s.index('if p.used == 2 {',begin)
    end=s.index('keys = &p.keys[slot]',first)
    learn=s.index('keys = &p.keys[slot]',end+10)
    stop=s.index('func writeStringEntry',learn)
    body=s[learn:stop]
    return s[:learn]+'''return p.learn(m,slot)
}
func (p *stringMapPair) learn(m map[string]string,slot uint8)(keys *shortMapKeys,x,y string) {
'''+body+s[stop:]

def generate(name):
    root=load(name)
    enc=root/'enc_runtime.go'
    s=(d/'base/internal/jit/codec/enc_runtime.go').read_text()
    if name in ('direct','directsplit'):s=isolate(s)
    if name in ('split','directsplit'):s=split(s)
    enc.write_text(s)
    subprocess.run(['gofmt','-w',enc],check=True)
    build(name)
if __name__=='__main__':
    for v in sys.argv[1:]:generate(v)

