from create import *
import json

def overlay():
    vers=subprocess.check_output(['go','version'],text=True).strip()
    if vers not in ('go version go1.26.12 linux/amd64','go version go1.27.5 linux/amd64'):raise RuntimeError(vers)
    g=Path(subprocess.check_output(['go','env','GOROOT'],text=True).strip())/'src'
    overlay={g/'internal/runtime/maps/pair_probe.go':e/'toolchain/runtime.go',g/'maps/pair_probe.go':e/'toolchain/public.go'}
    assert not any(f.exists() for f in overlay)
    out=d/'pair-overlay.json'
    out.write_text(json.dumps({'Replace':{str(k):str(v) for k,v in overlay.items()}},indent=2))
    os.environ['GOFLAGS']='-overlay='+str(out)
    return out

def patch(v):
    p=load(v)
    src=d/'combined/internal/jit/codec'
    r=p/'enc_runtime.go'
    s=(src/r.name).read_text()
    if 'read' in v or 'both' in v:
        s=s.replace('import (','import (\n"maps"',1)
        marker='if md.inList && pair != nil && len(m) == 2 {'
        assert s.count(marker)==2
        s=s.replace(marker,'''if len(m)==2 {
        if a,x,b,y,ok:=maps.ProbeReadPair(m);ok{return 22+len(a)+len(x)+len(b)+len(y),nil}
    }
    '''+marker,1)
        loc=s.rindex(marker)
        s=s[:loc]+'''if len(m)==2 {
        if a,x,b,y,ok:=maps.ProbeReadPair(m);ok {
            pos,err:=writeStringEntry(buf,6,a,x)
            if err!=nil{return pos,err}
            return writeStringEntry(buf,pos,b,y)
        }
    }
    '''+s[loc:]
    r.write_text(s)
    f=p/'dec_runtime.go'
    s=(src/f.name).read_text()
    if 'make' in v or 'both' in v:
        s=s.replace('import (','import (\n"maps"',1)
        marker='m := reuseOrMakeMap[string, string](stash, key, 2)'
        assert s.count(marker)==1
        s=s.replace(marker,'''if stash==nil {return maps.ProbeMakePair(k1,v1,k2,v2),22+n}
        '''+marker)
    f.write_text(s)
    test=d/v/'tests/synthetic_pair_probe_test.go'
    test.write_text((e/'toolchain/probe_test.go').read_text().replace('clear(alias)','for k:=range alias{delete(alias,k)}'))
    subprocess.run(['gofmt','-w',f,r,test],check=True)
    return p
if __name__=='__main__':
    overlay()
    for v in sys.argv[1:]:
        patch(v)
        build(v)
