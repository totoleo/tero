from create import *
import runtime
import json
def groupOverlay():
    path=runtime.overlay()
    g=Path(subprocess.check_output(['go','env','GOROOT'],text=True).strip())/'src'
    data=json.loads(path.read_text())
    data['Replace'][str(g/'internal/runtime/maps/small_group_probe.go')]=str(e/'toolchain/small.go')
    data['Replace'][str(g/'maps/small_group_probe.go')]=str(e/'toolchain/small_public.go')
    dest=d/'group-overlay.json'
    dest.write_text(json.dumps(data,indent=2))
    os.environ['GOFLAGS']='-overlay='+str(dest)
    return dest

def groupPatch(v):
    p=runtime.patch(v)
    enc=p/'enc_runtime.go'
    s=enc.read_text()
    if 'group' in v:
        if '"maps"' not in s: s=s.replace('import (','import (\n"maps"',1)
        n='if md.inList && pair != nil && len(m) == 2 {'
        assert s.count(n)==2
        s=s.replace(n,'''if g,ok:=maps.ProbeGroupFor(m);ok{
            size:=6+len(m)*8
            for {
                k,v,ok:=g.NextStringPair()
                if !ok{return size,nil}
                size+=len(k)+len(v)
            }
        }
        '''+n,1)
        a=s.rindex(n)
        s=s[:a]+'''if g,ok:=maps.ProbeGroupFor(m);ok {
            pos:=6
            for {
                k,v,ok:=g.NextStringPair()
                if !ok{return pos,nil}
                var err error
                pos,err=writeStringEntry(buf,pos,k,v)
                if err!=nil{return pos,err}
            }
        }
        '''+s[a:]
    enc.write_text(s)
    test=d/v/'tests/synthetic_pair_probe_test.go'
    s=test.read_text()
    s=s.replace('t.Helper()', '''t.Helper()
    if g,ok:=maps.ProbeGroupFor(m);ok {
        copy:=make(map[string]string)
        for {
            k,v,ok:=g.NextStringPair()
            if !ok {break}
            if _,dup:=copy[k];dup {t.Fatal("duplicate entry")}
            copy[k]=v
        }
        if !maps.Equal(copy,want) {t.Fatal("incomplete group")}
    }''')
    s=s.replace('check(nil, nil)','''check(nil, nil)
    for mask:=0;mask<256;mask++ {
        m:=make(map[string]string,8)
        want:=make(map[string]string)
        for i:=0;i<8;i++ {
            k,v:=fmt.Sprint(i), fmt.Sprint(i+mask)
            m[k]=v
            if (mask>>i)&1!=0{want[k]=v}
        }
        for k:=range m {if _,ok:=want[k];!ok {delete(m,k)}}
        check(m,want)
    }''')
    test.write_text(s)
    subprocess.run(['gofmt','-w',enc,test],check=True)
if __name__=='__main__':
    groupOverlay()
    for v in sys.argv[1:]:
        groupPatch(v)
        build(v)
