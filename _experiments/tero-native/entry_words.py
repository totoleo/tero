"""Stock-Go experiment for short key writes. Never carry metadata across public calls."""
from create import *
from fold import specialize
import tempfile

copy_text="""
func writeSmallWord(dst []byte, s string) int {
    n:=len(s)
    switch {
    case n>16:
        return copy(dst,s)
    case n>8:
        copy(dst[:8],s[:8])
        copy(dst[n-8:n],s[n-8:n])
    case n>=4:
        copy(dst[:4],s[:4])
        copy(dst[n-4:n],s[n-4:n])
    case n>=2:
        copy(dst[:2],s[:2])
        copy(dst[n-2:n],s[n-2:n])
    case n!=0:
        dst[0]=s[0]
    }
    return n
}
"""
packed_text="""
// Length + up to four bytes of key. On shorter keys, the next value's
// length overwrites the extra bytes. Check the entire pair first.
func keyWord(k string) (w [8]byte) {
    binary.BigEndian.PutUint32(w[:],uint32(len(k)))
    copy(w[4:],k)
    return
}

func (keys *shortMapKeys) writeWordPair(buf []byte,x,y string) int {
    a,b:=len(keys.first),len(keys.second)
    if a>4 || b>4 || 16+a+b+len(x)+len(y)>len(buf){return 0}
    *(*[8]byte)(buf)=keys.one
    pos:=4+a
    binary.BigEndian.PutUint32(buf[pos:],uint32(len(x)))
    pos+=4
    pos+=copy(buf[pos:],x)
    *(*[8]byte)(buf[pos:])=keys.two
    pos+=4+b
    binary.BigEndian.PutUint32(buf[pos:],uint32(len(y)))
    pos+=4
    return pos+copy(buf[pos:],y)
}
"""

def modify(s,v):
    if v=='byteWords':
        a=s.index('func writeStringEntry(')
        b=s.index('\n}',a)
        f=s[a:b].replace('copy(buf[pos:], k)','writeSmallWord(buf[pos:], k)').replace('copy(buf[pos:], v)','writeSmallWord(buf[pos:], v)')
        assert f.count('writeSmallWord(')==2
        return s[:a]+f+s[b:]+copy_text
    if v=='groupPrefix':
        s=specialize(s,False)
        a='var err error\n                    pos,err=writeStringEntry(buf,pos,keys.first,x)'
        assert s.count(a)==1
        s=s.replace(a,'if n:=keys.writeWordPair(buf[pos:],x,y);n!=0{pos+=n;continue}\n'+a)
    elif v!='cachedWords':raise ValueError(v)
    s=s.replace('type shortMapKeys struct{ first, second string }','type shortMapKeys struct{ first, second string; one,two [8]byte }')
    a='// Long keys are valid for this entry'
    assert s.count(a)==1
    s=s.replace(a,'''if len(keys.first)<=4 && len(keys.second)<=4 {
        keys.one=keyWord(keys.first)
        keys.two=keyWord(keys.second)
    }
    '''+a)
    a='pos, err := writeStringEntry(buf, 6, keys.first, x)'
    assert s.count(a)==1
    return s.replace(a,'if n:=keys.writeWordPair(buf[6:],x,y);n!=0{return 6+n,nil}\n'+a)+packed_text
def test_words(v):
    with tempfile.TemporaryDirectory(dir=d) as td:
        root=Path(td)/v
        shutil.copytree(d/v,root)
        for f in ('group_fold_test.go','short_keys_test.go'):
            shutil.copyfile(e/'extra'/f,root/'internal/jit/codec'/f)
        folder=e/'raw/word-check'
        folder.mkdir(exist_ok=True)
        with (folder/(v+'.log')).open('w') as out:
            cmd=['go','test','-mod=readonly','-gcflags=all=-d=checkptr=2','-count=1','-v','-run','^Test(GroupFold|ShortKeyRoundTrip|MapList)','./internal/jit/codec']
            subprocess.run(cmd,stdout=out,stderr=subprocess.STDOUT,cwd=root,check=True)
if __name__=='__main__':
    test_words('delivery')
    for v in ('byteWords','cachedWords','groupPrefix'):
        root=d/v
        if not root.exists():shutil.copytree(d/'delivery',root)
        f=Path('internal/jit/codec/enc_runtime.go')
        (root/f).write_text(modify((d/'delivery'/f).read_text(),v))
        subprocess.run(['gofmt','-w',root/f],check=True)
        test_words(v)
        build(v)
